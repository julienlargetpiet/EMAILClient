package main

import (
    "html/template"
    "log"
    "net/http"
    "strings"
    "unicode"
    "unicode/utf8"

    "github.com/emersion/go-imap/v2"
)

type MailboxManagementRow struct {
    Name             string
    ProtectionReason string
}

type MailboxManagementPage struct {
    Mailboxes []MailboxManagementRow
    Status    string
    Error     string
}

func IsReservedMailboxName(name string) bool {

    switch strings.ToLower(name) {

    case "inbox",
        "sent",
        "drafts",
        "trash",
        "junk",
        "spam",
        "archive":

        return true

    default:

        return false
    }
}

func MailboxProtectionReason(
    mailbox *imap.ListData,
    mailboxes []*imap.ListData,
) string {

    if IsReservedMailboxName(mailbox.Mailbox) {
        return "System mailbox"
    }

    for _, attr := range mailbox.Attrs {

        switch attr {

        case imap.MailboxAttrSent,
            imap.MailboxAttrTrash,
            imap.MailboxAttrDrafts,
            imap.MailboxAttrJunk,
            imap.MailboxAttrArchive,
            imap.MailboxAttrAll,
            imap.MailboxAttrFlagged,
            imap.MailboxAttrImportant:

            return "Special-use mailbox"

        case imap.MailboxAttrNoSelect,
            imap.MailboxAttrNonExistent,
            imap.MailboxAttrRemote:

            return "Unavailable or remote mailbox"

        case imap.MailboxAttrHasChildren:

            return "Contains submailboxes"
        }
    }

    if mailbox.Delim != 0 {

        prefix := mailbox.Mailbox +
            string(mailbox.Delim)

        for _, other := range mailboxes {

            if strings.HasPrefix(
                other.Mailbox,
                prefix,
            ) {

                return "Contains submailboxes"
            }
        }
    }

    return ""
}

func ValidNewMailboxName(name string) bool {

    if name == "" ||
        len(name) > 255 ||
        !utf8.ValidString(name) ||
        strings.TrimSpace(name) != name {

        return false
    }

    if IsReservedMailboxName(name) {
        return false
    }

    if strings.ContainsAny(name, "*%") {
        return false
    }

    for _, character := range name {

        if unicode.IsControl(character) {
            return false
        }
    }

    return true
}

func FindMailbox(
    mailboxes []*imap.ListData,
    name string,
) *imap.ListData {

    for _, mailbox := range mailboxes {

        if mailbox.Mailbox == name {
            return mailbox
        }

        if strings.EqualFold(name, "INBOX") &&
            strings.EqualFold(mailbox.Mailbox, "INBOX") {

            return mailbox
        }
    }

    return nil
}

func MailboxManagementHandler(
    pool *IMAPPool,
    origin string,
    tmpl *template.Template,
) http.HandlerFunc {

    return func(
        w http.ResponseWriter,
        r *http.Request,
    ) {

        switch r.Method {

        case http.MethodGet:

        case http.MethodPost:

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
                4096,
            )

            if err := r.ParseForm(); err != nil {

                http.Error(
                    w,
                    "Invalid mailbox form",
                    http.StatusBadRequest,
                )

                return
            }

        default:

            w.Header().Set("Allow", "GET, POST")

            http.Error(
                w,
                "Method not allowed",
                http.StatusMethodNotAllowed,
            )

            return
        }

        client, err := pool.Acquire(r.Context())

        if err != nil {

            log.Println("IMAP connection failed:", err)

            http.Error(
                w,
                "Unable to connect to IMAP",
                http.StatusBadGateway,
            )

            return
        }

        reusable := true

        defer func() {
        
            pool.Release(client, reusable)
        
        }()

        mailboxes, err := ListMailboxes(client)

        if err != nil {

            log.Println("Mailbox listing failed:", err)

            http.Error(
                w,
                "Unable to retrieve mailboxes",
                http.StatusBadGateway,
            )

            return
        }

        view := MailboxManagementPage{}

        for _, mailbox := range mailboxes {

            view.Mailboxes = append(
                view.Mailboxes,
                MailboxManagementRow{
                    Name: mailbox.Mailbox,
                    ProtectionReason: MailboxProtectionReason(
                        mailbox,
                        mailboxes,
                    ),
                },
            )
        }

        render := func() {

            w.Header().Set(
                "Content-Type",
                "text/html; charset=utf-8",
            )

            if err := tmpl.ExecuteTemplate(
                w,
                "mailboxes.html",
                view,
            ); err != nil {

                log.Println(
                    "Mailbox template rendering failed:",
                    err,
                )
            }
        }

        if r.Method == http.MethodGet {

            switch r.URL.Query().Get("status") {

            case "created":

                view.Status = "Mailbox successfully created."

            case "renamed":

                view.Status = "Mailbox successfully renamed."

            case "deleted":

                view.Status = "Mailbox successfully deleted."
            }

            render()
            return
        }

        action := r.PostForm.Get("action")
        name := r.PostForm.Get("mailbox")
        newName := r.PostForm.Get("new_name")

        var status string

        switch action {

        case "create":

            if !ValidNewMailboxName(newName) {

                view.Error = "Invalid mailbox name."
                render()
                return
            }

            if FindMailbox(mailboxes, newName) != nil {

                view.Error = "This mailbox already exists."
                render()
                return
            }

            err = CreateMailbox(client, newName)

            status = "created"

        case "rename", "delete":

            mailbox := FindMailbox(mailboxes, name)

            if mailbox == nil {

                view.Error = "Mailbox no longer exists."
                render()
                return
            }

            reason := MailboxProtectionReason(
                mailbox,
                mailboxes,
            )

            if reason != "" {

                view.Error = "Protected mailbox: " + reason
                render()
                return
            }

            if action == "rename" {

                if !ValidNewMailboxName(newName) {

                    view.Error = "Invalid new mailbox name."
                    render()
                    return
                }

                if FindMailbox(mailboxes, newName) != nil {

                    view.Error = "The destination mailbox already exists."
                    render()
                    return
                }

                err = RenameMailbox(
                    client,
                    mailbox.Mailbox,
                    newName,
                )

                status = "renamed"

            } else {

                if r.PostForm.Get("confirmed") != "true" {

                    view.Error = "Mailbox deletion must be confirmed."
                    render()
                    return
                }

                // Check whether the mailbox is empty.
                data, statusErr := client.Status(
                    mailbox.Mailbox,
                    &imap.StatusOptions{
                        NumMessages: true,
                    },
                ).Wait()

                if statusErr != nil ||
                    data == nil ||
                    data.NumMessages == nil {

                    log.Println(
                        "Mailbox status verification failed:",
                        statusErr,
                    )

                    view.Error = "Unable to verify mailbox contents."
                    render()
                    return
                }

                if *data.NumMessages != 0 {

                    view.Error = "Only empty mailboxes can be deleted."
                    render()
                    return
                }

                err = DeleteMailbox(
                    client,
                    mailbox.Mailbox,
                )

                status = "deleted"
            }

        default:

            http.Error(
                w,
                "Invalid mailbox action",
                http.StatusBadRequest,
            )

            return
        }

        if err != nil {

            log.Println(
                "Mailbox operation failed:",
                err,
            )

            view.Error = "Mailbox operation could not be confirmed. Refresh the list before retrying."
            render()
            return
        }

        http.Redirect(
            w,
            r,
            "/mailboxes?status="+status,
            http.StatusSeeOther,
        )
    }
}


