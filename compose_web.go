package main

import (
    "bytes"
    "fmt"
    "html/template"
    "log"
    "net/http"
    "net/mail"
    "strings"
    "io"
    "mime"
    "mime/multipart"
    "path/filepath"
    "time"

    "github.com/emersion/go-imap/v2"
    "github.com/emersion/go-imap/v2/imapclient"
)

const (
    MaxAttachments          = 20
    MaxAttachmentsTotalSize = 15 * 1024 * 1024
    MaxComposeRequestSize   = 18 * 1024 * 1024
    MaxMultipartMemory      = 2 * 1024 * 1024
)

type ComposePage struct {
    From    string
    To      string
    CC      string
    BCC     string
    Subject string
    Text    string
    Format  string
    Reply   *ReplyTarget
    IncludeOriginalAttachments bool

    Status  string
    Error   string
}

func ParseComposeRecipients(value string) ([]string, error) {

    value = strings.TrimSpace(value)

    if value == "" {
        return nil, nil
    }

    if strings.ContainsAny(value, "\r\n") {
        return nil, fmt.Errorf("Invalid recipient field")
    }

    addresses, err := mail.ParseAddressList(value) // correct multiple email parsing

    if err != nil {
        return nil, err
    }

    recipients := make([]string, 0, len(addresses))

    for _, address := range addresses {

        recipients = append(
            recipients,
            address.String(),
        )
    }

    return recipients, nil
}

func SaveSentCopy(
    client *imapclient.Client,
    raw []byte,
) error {

    //client, err := ConnectIMAP(config)

    //if err != nil {
    //    return err
    //}

    //defer client.Close()

    mailboxes, err := FindMailboxesByAttribute(
        client,
        imap.MailboxAttrSent,
    )

    if err != nil {
        return err
    }

    if len(mailboxes) != 1 {

        return fmt.Errorf(
            "Expected one Sent mailbox, found %d",
            len(mailboxes),
        )
    }

    _, err = AppendMessage(
        client,
        mailboxes[0],
        raw,
        []imap.Flag{imap.FlagSeen},
    )

    return err
}

func ComposeHandler(
    smtpConfig SMTPConfig,
    pool *IMAPPool,
    origin string,
    tmpl *template.Template,
) http.HandlerFunc {

    return func(
        w http.ResponseWriter,
        r *http.Request,
    ) {

        defer LogDuration("ComposeHandler "+r.Method, time.Now())

        var client *imapclient.Client
        
        reusable := true
        
        getIMAPClient := func() (*imapclient.Client, error) {
        
            if client != nil {
                return client, nil
            }
        
            connected, err := pool.Acquire(r.Context())
        
            if err != nil {
                return nil, err
            }
        
            client = connected
        
            return client, nil
        }
        
        defer func() {
        
            if client != nil {
        
                pool.Release(client, reusable)
            }
        
        }()


        view := ComposePage{
            From: smtpConfig.User,
            Format: "plain",
        }

        render := func() {

            w.Header().Set(
                "Content-Type",
                "text/html; charset=utf-8",
            )

            err := tmpl.ExecuteTemplate(
                w,
                "compose.html",
                view,
            )

            if err != nil {
                log.Println(
                    "Compose template rendering failed:",
                    err,
                )
            }
        }

        switch r.Method {

        case http.MethodGet:

            switch r.URL.Query().Get("status") {

            case "sent":
                view.Status = "Email successfully submitted."

            case "sent-not-saved":
                view.Status = "Email submitted, but the Sent copy could not be saved."

            case "draft-saved":
                view.Status = "Draft successfully saved."

            }

            if view.Status != "" &&
                r.URL.Query().Get("answered") == "failed" {
            
                view.Status += " The original message could not be marked as answered."
            }

            if view.Status != "" &&
                r.URL.Query().Get("draft_cleanup") == "failed" {

                view.Status += " The previous draft could not be removed."
            }

            target, err := ParseReplyTarget(r.URL.Query())
            
            if err != nil {
            
                http.Error(
                    w,
                    "Invalid reply target",
                    http.StatusBadRequest,
                )
            
                return
            }
            
            if target != nil {
            
                client, err := getIMAPClient()

                if err != nil {

                    log.Println("IMAP connection failed:", err)

                    view.Error = "Unable to connect to the mail server."
                    render()
                    return
                }

                envelope, original, err := LoadReplyOriginal(
                    client,
                    target,
                )


                if err != nil {
           
                    reusable = false

                    log.Println("Original message retrieval failed:", err)
            
                    view.Error = "Unable to retrieve the original message. Please reopen it."
                    render()
                    return
                }
            
                view.Reply = target
                view.Format = "plain"
                
                switch target.Mode {
                
                case "reply", "reply-all":
                
                    view.To, view.CC = ReplyRecipients(
                        envelope,
                        smtpConfig.User,
                        target.Mode == "reply-all",
                    )
                
                    view.Subject = ReplySubject(envelope.Subject)
                
                    view.Text = QuoteOriginal(
                        envelope,
                        original,
                    )
                
                case "forward":
                
                    view.Subject = ForwardSubject(
                        envelope.Subject,
                    )
                
                    view.Text = ForwardOriginal(
                        envelope,
                        original,
                    )
                
                    view.IncludeOriginalAttachments =
                        len(original.Attachments) > 0

                case "draft":
            
                    view.To = DraftRecipients(envelope.To)
                    view.CC = DraftRecipients(envelope.Cc)
                    view.BCC = DraftRecipients(envelope.Bcc)
            
                    view.Subject = envelope.Subject
            
                    if original.HTML != "" {
            
                        view.Format = "html"
                        view.Text = original.HTML
            
                    } else {
            
                        view.Format = "plain"
                        view.Text = original.Text
                    }
            
                    view.IncludeOriginalAttachments =
                        len(original.Attachments) > 0

                }

            }

            render()
            return

        case http.MethodPost:


        default:

            w.Header().Set("Allow", "GET, POST")

            http.Error(
                w,
                "Method not allowed",
                http.StatusMethodNotAllowed,
            )

            return
        }

        if r.Header.Get("Origin") != origin {

            http.Error(
                w,
                "Invalid origin",
                http.StatusForbidden,
            )

            return
        }

        r.Body = http.MaxBytesReader(
            w,
            r.Body,
            MaxComposeRequestSize,
        )
        
        if err := r.ParseMultipartForm(
            MaxMultipartMemory,
        ); err != nil {
        
            http.Error(
                w,
                "Invalid or oversized compose form",
                http.StatusBadRequest,
            )
        
            return
        }
        
        // Remove temporary files when the handler returns.
        defer r.MultipartForm.RemoveAll()

        saveDraft := r.PostForm.Get("action") == "draft"

        view.To = r.PostForm.Get("to")
        view.CC = r.PostForm.Get("cc")
        view.BCC = r.PostForm.Get("bcc")
        view.Subject = r.PostForm.Get("subject")
        view.Text = r.PostForm.Get("text")
        view.Format = r.PostForm.Get("format")

        target, err := ParseReplyTarget(r.PostForm)
        
        if err != nil {
        
            http.Error(
                w,
                "Invalid reply target",
                http.StatusBadRequest,
            )
        
            return
        }
        
        view.Reply = target

        view.IncludeOriginalAttachments =
            target != nil &&
            (target.Mode == "forward" ||
                target.Mode == "draft") &&
            r.PostForm.Get("include_original_attachments") == "true"


        to, toErr := ParseComposeRecipients(view.To)
        cc, ccErr := ParseComposeRecipients(view.CC)
        bcc, bccErr := ParseComposeRecipients(view.BCC)

        if toErr != nil ||
            ccErr != nil ||
            bccErr != nil {

            view.Error = "Invalid recipient address."
            render()
            return
        }

        if !saveDraft && len(to) == 0 {

            view.Error = "At least one To recipient is required."
            render()
            return
        }

        if len(to) + len(cc) + len(bcc) > 100 {

            view.Error = "Too many recipients."
            render()
            return
        }

        if strings.ContainsAny(view.Subject, "\r\n") ||
            len(view.Subject) > 512 {

            view.Error = "Invalid message subject."
            render()
            return
        }

        if len(view.Text) > 256*1024 {

            view.Error = "Message body is too large."
            render()
            return
        }

        attachments, err := ParseComposeAttachments(
            r.MultipartForm.File["attachments"],
        )
        
        if err != nil {
        
            log.Println("Attachment parsing failed:", err)
        
            view.Error = err.Error()
            render()
            return
        }

        plainText, htmlBody, err := FormatEmailBody(
            view.Text,
            view.Format,
        )
        
        if err != nil {
        
            log.Println("Email formatting failed:", err)
        
            view.Error = "Unable to format the message."
            render()
            return
        }
        
        // Conversion may increase the original content size.
        if len(plainText) > 1024*1024 ||
            len(htmlBody) > 1024*1024 {
        
            view.Error = "Formatted message body is too large."
            render()
            return
        }

        email := Email{
            From:    smtpConfig.User,
            To:      to,
            CC:      cc,
            BCC:     bcc,
            Subject: view.Subject,

            Text:    plainText,
            HTML:    htmlBody,
            Attachments: attachments,
        }

        if view.Reply != nil {
        
       
            client, err := getIMAPClient()

            if err != nil {

                log.Println("IMAP connection failed:", err)

                view.Error = "Unable to connect to the mail server."
                render()
                return
            }

            envelope, original, err := LoadReplyOriginal(
                client,
                view.Reply,
            )


            if err != nil {
       
                reusable = false

                log.Println("Reply source retrieval failed:", err)
        
                view.Error = "The original message is no longer available."
                render()
                return
            }
        
            switch view.Reply.Mode {
            
            case "reply", "reply-all":
            
                email.InReplyTo, email.References = ReplyThread(
                    envelope,
                    original,
                )
            
            case "forward":
            
                if view.IncludeOriginalAttachments {
            
                    merged, err := MergeForwardAttachments(
                        email.Attachments,
                        original.Attachments,
                    )
            
                    if err != nil {
            
                        view.Error = err.Error()
                        render()
                        return
                    }
            
                    email.Attachments = merged
                }

            case "draft":
            
                email.InReplyTo = DraftThreadIDs(
                    envelope.InReplyTo,
                )
            
                email.References = DraftThreadIDs(
                    original.References,
                )
            
                if view.IncludeOriginalAttachments {
            
                    merged, err := MergeForwardAttachments(
                        email.Attachments,
                        original.Attachments,
                    )
            
                    if err != nil {
            
                        view.Error = err.Error()
                        render()
                        return
                    }
            
                    email.Attachments = merged
                }

            }

        }

        composed, err := ComposeEmail(
            email,
            smtpConfig.Host,
            saveDraft,
        )

        if err != nil {

            log.Println("Email composition failed:", err)

            view.Error = "Unable to compose email."
            render()
            return
        }

        if len(composed.Raw) > MaxMessageSize ||
            len(composed.SentRaw) > MaxMessageSize {
        
            view.Error = "The composed email exceeds the message size limit."
            render()
            return
        }

        if saveDraft {

            client, err := getIMAPClient()

            if err != nil {

                log.Println("IMAP connection failed:", err)

                view.Error = "Unable to connect to the mail server."
                render()
                return
            }

            if err := SaveDraft(
                client,
                composed.SentRaw,
            ); err != nil {
       
                reusable = false

                log.Println("Draft saving failed:", err)
        
                view.Error = "Draft saving could not be confirmed. Check Drafts before retrying."
                render()
                return
            }
        
            redirectURL := "/compose?status=draft-saved"
        
            // Delete the previous version only after
            // successfully storing the new version.
            if view.Reply != nil &&
                view.Reply.Mode == "draft" {
        
                if err := DeleteStoredDraft(
                    client,
                    view.Reply,
                ); err != nil {
        
                    log.Println("Old draft cleanup failed:", err)
        
                    redirectURL += "&draft_cleanup=failed"
                }
            }
        
            http.Redirect(
                w,
                r,
                redirectURL,
                http.StatusSeeOther,
            )
        
            return
        }

        err = SendMail(
            smtpConfig,
            composed.EnvelopeFrom,
            composed.Recipients,
            bytes.NewReader(composed.Raw),
        )

        if err != nil {

            log.Println("SMTP submission failed:", err)

            view.Error = "Email submission could not be confirmed. Verify before retrying."
            render()
            return
        }

        status := "sent"

        client, imapErr := getIMAPClient()
        
        if imapErr != nil {
        
            log.Println("IMAP connection failed:", imapErr)
        
            status = "sent-not-saved"
        
        } else if err := SaveSentCopy(
            client,
            composed.SentRaw,
        ); err != nil {
       
            reusable = false

            log.Println("Saving Sent copy failed:", err)
        
            status = "sent-not-saved"
        }
        
        redirectURL := "/compose?status=" + status

        if view.Reply != nil {
        
            switch view.Reply.Mode {
        
            case "reply", "reply-all":
       
                if client == nil {

                    redirectURL += "&answered=failed"

                } else if err := MarkReplyAnswered(
                    client,
                    view.Reply,
                ); err != nil {
       
                    reusable = false

                    log.Println("Unable to mark original as answered:", err)
        
                    redirectURL += "&answered=failed"
                }
        
            case "draft":
        
                if client == nil {

                    redirectURL += "&draft_cleanup=failed"

                } else if err := DeleteStoredDraft(
                    client,
                    view.Reply,
                ); err != nil {
       
                    reusable = false

                    log.Println("Sent draft cleanup failed:", err)
        
                    redirectURL += "&draft_cleanup=failed"
                }
            }
        }

        http.Redirect(
            w,
            r,
            redirectURL,
            http.StatusSeeOther,
        )


    }
}

func ParseComposeAttachments(
    files []*multipart.FileHeader,
) ([]Attachment, error) {

    if len(files) > MaxAttachments {
        return nil, fmt.Errorf("Too many attachments")
    }

    attachments := make([]Attachment, 0, len(files))

    var totalSize int64

    for _, fileHeader := range files {

        remaining := int64(MaxAttachmentsTotalSize) - totalSize

        if fileHeader.Size > remaining {
            return nil, fmt.Errorf("Attachments are too large")
        }

        file, err := fileHeader.Open()

        if err != nil {
            return nil, err
        }

        data, err := io.ReadAll(
            io.LimitReader(file, remaining + 1),
        )

        file.Close()

        if err != nil {
            return nil, err
        }

        if int64(len(data)) > remaining {
            return nil, fmt.Errorf("Attachments are too large")
        }

        totalSize += int64(len(data))

        filename := SafeAttachmentFilename(
            fileHeader.Filename,
        )

        contentType := mime.TypeByExtension(
            strings.ToLower(filepath.Ext(filename)),
        )

        // Fall back to binary signature detection.
        if contentType == "" {
            contentType = http.DetectContentType(data)
        }

        attachments = append(
            attachments,
            Attachment{
                Filename:    filename,
                ContentType: contentType,
                Data:        data,
            },
        )
    }

    return attachments, nil
}

func SaveDraft(client *imapclient.Client, 
               raw []byte) error {

    //client, err := ConnectIMAP(config)

    //if err != nil {
    //    return err
    //}

    //defer client.Close()

    mailboxes, err := FindMailboxesByAttribute(
        client,
        imap.MailboxAttrDrafts,
    )

    if err != nil {
        return err
    }

    if len(mailboxes) != 1 {
        return fmt.Errorf("Expected exactly one Drafts mailbox")
    }

    _, err = AppendMessage(
        client,
        mailboxes[0],
        raw,
        []imap.Flag{
            imap.FlagDraft,
            imap.FlagSeen,
        },
    )

    return err
}





