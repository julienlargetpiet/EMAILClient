package main

import (
    "fmt"
    "strings"

    "github.com/emersion/go-imap/v2"
)

func ForwardSubject(subject string) string {

    subject = strings.TrimSpace(subject)

    lower := strings.ToLower(subject)

    if strings.HasPrefix(lower, "fwd:") ||
        strings.HasPrefix(lower, "fw:") {

        return subject
    }

    return "Fwd: " + subject
}

func FormatForwardAddresses(
    addresses []imap.Address,
) string {

    var values []string

    for _, address := range addresses {

        addr := address.Addr()

        if addr == "" {
            continue
        }

        if address.Name != "" {

            addr = fmt.Sprintf(
                "%s <%s>",
                address.Name,
                addr,
            )
        }

        values = append(values, addr)
    }

    return strings.Join(values, ", ")
}

func ForwardOriginal(
    envelope *imap.Envelope,
    email *ParsedEmail,
) string {

    text := OriginalMessageText(email)

    from := FormatForwardAddresses(envelope.From)
    to := FormatForwardAddresses(envelope.To)
    cc := FormatForwardAddresses(envelope.Cc)

    var ccLine string

    if cc != "" {
        ccLine = "CC: " + cc + "\n"
    }

    return fmt.Sprintf(
        "\n\n---------- Forwarded message ----------\n\n"+
            "From: %s\n"+
            "Date: %s\n"+
            "Subject: %s\n"+
            "To: %s\n"+
            "%s\n"+
            "%s\n\n"+
            "-------- End forwarded message --------\n",

        from,
        envelope.Date.Format("2006-01-02 15:04 MST"),
        envelope.Subject,
        to,
        ccLine,
        text,
    )
}

func MergeForwardAttachments(
    uploaded []Attachment,
    original []Attachment,
) ([]Attachment, error) {

    if len(uploaded) + len(original) > MaxAttachments {

        return nil, fmt.Errorf(
            "Too many attachments",
        )
    }

    attachments := make(
        []Attachment,
        0,
        len(uploaded) + len(original),
    )

    attachments = append(attachments, uploaded...)

    for _, attachment := range original {

        attachment.Filename = SafeAttachmentFilename(
            attachment.Filename,
        )

        attachments = append(
            attachments,
            attachment,
        )
    }

    var totalSize int64

    for _, attachment := range attachments {

        totalSize += int64(len(attachment.Data))

        if totalSize > MaxAttachmentsTotalSize {

            return nil, fmt.Errorf(
                "Combined attachments exceed the size limit",
            )
        }
    }

    return attachments, nil
}

