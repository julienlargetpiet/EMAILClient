package main

import (
    "bytes"
    "fmt"
    "io"
    "strings"
    "time"

    "github.com/emersion/go-message/mail"
)

type Email struct {
    From        string
    To          []string
    CC          []string
    BCC         []string
    Subject     string
    Text        string
    HTML        string
    Attachments []Attachment

    InReplyTo []string
    References []string
}

type ComposedEmail struct {
    EnvelopeFrom string
    Recipients   []string

    Raw          []byte
    SentRaw      []byte
}


func ComposeEmail(
    email Email,
    hostname string,
    allowEmptyRecipients bool,
) (*ComposedEmail, error) {

    from, err := mail.ParseAddress(email.From)

    if err != nil {
        return nil, fmt.Errorf("Invalid sender: %w", err)
    }

    if strings.ContainsAny(email.Subject, "\r\n") {
        return nil, fmt.Errorf("Invalid subject")
    }

    composed := &ComposedEmail{
        EnvelopeFrom: from.Address,
    }

    var header mail.Header

    header.SetAddressList("From", []*mail.Address{from})
    header.SetSubject(email.Subject)
    header.SetDate(time.Now())

    if err := header.GenerateMessageIDWithHostname(hostname); err != nil {
        return nil, fmt.Errorf("Message-ID generation failed: %w", err)
    }

    if len(email.InReplyTo) > 0 {
        header.SetMsgIDList(
            "In-Reply-To",
            email.InReplyTo,
        )
    }
    
    if len(email.References) > 0 {
        header.SetMsgIDList(
            "References",
            email.References,
        )
    }

    groups := []struct {
        Header    string
        Addresses []string
    }{
        {"To", email.To},
        {"Cc", email.CC},
        {"Bcc", email.BCC},
    }

    var bccAddresses []*mail.Address

    for _, group := range groups {

        var addresses []*mail.Address
    
        for _, value := range group.Addresses {
    
            address, err := mail.ParseAddress(value)
    
            if err != nil {
                return nil, fmt.Errorf("Invalid recipient: %w", err)
            }
    
            addresses = append(addresses, address)
    
            composed.Recipients = append(
                composed.Recipients,
                address.Address,
            )
        }
    
        if group.Header == "Bcc" {
    
            bccAddresses = addresses
    
        } else if len(addresses) > 0 {
    
            header.SetAddressList(group.Header, addresses)
    
        }
    }

    if !allowEmptyRecipients && len(composed.Recipients) == 0 {
        return nil, fmt.Errorf("No recipients specified")
    }

    var buffer bytes.Buffer

    writer, err := mail.CreateWriter(&buffer, header) // writes header and already create the multipart/mixed (root) container

    if err != nil {
        return nil, err
    }

    inline, err := writer.CreateInline() // create a nested MIME multipart/alternative container, nested to multipart/mixed

    if err != nil {
        return nil, err
    }

    var textHeader mail.InlineHeader
    textHeader.Set(
        "Content-Type",
        "text/plain; charset=UTF-8",
    )

    textPart, err := inline.CreatePart(textHeader)

    if err != nil {
        return nil, err
    }

    if err := WriteMIMEPart(textPart, []byte(email.Text)); err != nil {
        return nil, err
    }

    if email.HTML != "" {

        var htmlHeader mail.InlineHeader
        htmlHeader.Set(
            "Content-Type",
            "text/html; charset=UTF-8",
        )

        htmlPart, err := inline.CreatePart(htmlHeader)

        if err != nil {
            return nil, err
        }

        if err := WriteMIMEPart(htmlPart, []byte(email.HTML)); err != nil {
            return nil, err
        }
    }

    if err := inline.Close(); err != nil {
        return nil, err
    }

    for _, attachment := range email.Attachments {

        if strings.ContainsAny( // defensive security check
            attachment.Filename+attachment.ContentType,
            "\r\n",
        ) {
            return nil, fmt.Errorf("Invalid attachment metadata")
        }

        var attachmentHeader mail.AttachmentHeader

        contentType := attachment.ContentType

        if contentType == "" {
            contentType = "application/octet-stream"
        }

        attachmentHeader.Set("Content-Type", contentType)
        attachmentHeader.SetFilename(attachment.Filename)

        part, err := writer.CreateAttachment(attachmentHeader) // creates an individual part of the root container

        if err != nil {
            return nil, err
        }

        if err := WriteMIMEPart(part, attachment.Data); err != nil {
            return nil, err
        }
    }

    if err := writer.Close(); err != nil {
        return nil, err
    }

    composed.Raw = buffer.Bytes()

    sentRaw, err := BuildSentRaw(composed.Raw, bccAddresses)
    
    if err != nil {
        return nil, fmt.Errorf(
            "Unable to build Sent copy: %w",
            err,
        )
    }
    
    composed.SentRaw = sentRaw

    return composed, nil
}

func WriteMIMEPart(
    writer io.WriteCloser,
    data []byte,
) error {

    _, err := writer.Write(data)

    closeErr := writer.Close()

    if err != nil {
        return err
    }

    return closeErr
}

func BuildSentRaw(
    raw []byte,
    bcc []*mail.Address,
) ([]byte, error) {

    if len(bcc) == 0 {
        return raw, nil
    }

    var header mail.Header

    header.SetAddressList("Bcc", bcc)

    bccField, err := header.Raw("Bcc")

    if err != nil {
        return nil, err
    }

    sentRaw := make(
        []byte,
        0,
        len(bccField) + len(raw),
    )

    sentRaw = append(sentRaw, bccField...)
    sentRaw = append(sentRaw, raw...)

    return sentRaw, nil
}



