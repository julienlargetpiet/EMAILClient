package main

import (
    "fmt"
    "net/mail"
    "net/url"
    "strconv"
    "strings"

    "github.com/emersion/go-imap/v2"
    "github.com/emersion/go-imap/v2/imapclient"
)

type ReplyTarget struct {
    Mode        string
    Mailbox     string
    UID         imap.UID
    UIDValidity uint32
}

func ParseReplyTarget(
    values url.Values,
) (*ReplyTarget, error) {

    mode := values.Get("mode")

    if mode == "" {
        return nil, nil
    }

    switch mode {
    
    case "reply", "reply-all", "forward", "draft":
    
        // Supported composition modes.
    
    default:
    
        return nil, fmt.Errorf("Invalid composition mode")
    }

    mailbox := values.Get("mailbox")

    uid, uidErr := strconv.ParseUint(
        values.Get("uid"), 10, 32,
    )

    validity, validityErr := strconv.ParseUint(
        values.Get("uidvalidity"), 10, 32,
    )

    if mailbox == "" ||
        uidErr != nil ||
        uid == 0 ||
        validityErr != nil ||
        validity == 0 {

        return nil, fmt.Errorf("Invalid reply target")
    }

    return &ReplyTarget{
        Mode:        mode,
        Mailbox:     mailbox,
        UID:         imap.UID(uid),
        UIDValidity: uint32(validity),
    }, nil
}

func LoadReplyOriginal(
    client *imapclient.Client,
    target *ReplyTarget,
) (*imap.Envelope, *ParsedEmail, error) {

    //client, err := ConnectIMAP(config)

    //if err != nil {
    //    return nil, nil, err
    //}

    //defer client.Close()

    if target.Mode == "draft" {
    
        if err := CheckDraftMailbox(
            client,
            target.Mailbox,
        ); err != nil {
    
            return nil, nil, err
        }
    }

    message, raw, err := FetchMessage(
        client,
        target.Mailbox,
        target.UID,
        target.UIDValidity,
    )

    if err != nil {
        return nil, nil, err
    }

    if message.Envelope == nil {
        return nil, nil, fmt.Errorf("Missing message envelope")
    }

    if target.Mode == "draft" &&
        !HasFlag(message.Flags, string(imap.FlagDraft)) {
    
        return nil, nil, fmt.Errorf(
            "The original message is not a draft",
        )
    }

    email, err := ParseEmail(raw)

    if err != nil {
        return nil, nil, err
    }

    return message.Envelope, email, nil
}

func ReplyRecipients(
    envelope *imap.Envelope,
    ownAddress string,
    replyAll bool,
) (string, string) {

    seen := make(map[string]bool)

    seen[strings.ToLower(ownAddress)] = true

    collect := func(addresses []imap.Address) []string {

        var recipients []string

        for _, address := range addresses {

            addr := address.Addr()

            if addr == "" {
                continue
            }

            if _, err := mail.ParseAddress(addr); err != nil {
                continue
            }

            key := strings.ToLower(addr)

            if seen[key] {
                continue
            }

            seen[key] = true

            recipient := mail.Address{
                Name:    address.Name,
                Address: addr,
            }

            recipients = append(
                recipients,
                recipient.String(),
            )
        }

        return recipients
    }

    primary := envelope.ReplyTo

    if len(primary) == 0 {
        primary = envelope.From
    }

    to := collect(primary)

    // Handle replies to our own sent messages.
    if len(to) == 0 &&
        len(envelope.From) == 1 &&
        strings.EqualFold(
            envelope.From[0].Addr(),
            ownAddress,
        ) {

        to = collect(envelope.To)
    }

    var cc []string

    if replyAll {

        cc = append(cc, collect(envelope.To)...)
        cc = append(cc, collect(envelope.Cc)...)
    }

    // Our compose handler requires at least one To recipient.
    if len(to) == 0 && len(cc) > 0 {
        to = cc
        cc = nil
    }

    return strings.Join(to, ", "), strings.Join(cc, ", ")
}

func ReplySubject(subject string) string {

    subject = strings.TrimSpace(subject)

    if strings.HasPrefix(
        strings.ToLower(subject),
        "re:",
    ) {
        return subject
    }

    return "Re: " + subject
}

func OriginalMessageText(email *ParsedEmail) string {

    text := email.Text

    // HTML-only email: generate a plain-text representation.
    if text == "" && email.HTML != "" {

        plain, _, err := FormatEmailBody(
            email.HTML,
            "html",
        )

        if err == nil {
            text = plain
        }
    }

    text = strings.ReplaceAll(text, "\r\n", "\n")
    text = strings.ReplaceAll(text, "\r", "\n")

    // Avoid excessively large quotations.
    characters := []rune(text)

    if len(characters) > 16384 {

        text = string(characters[:16384]) +
            "\n[Original message truncated]"
    }

    return text
}


func QuoteOriginal(
    envelope *imap.Envelope,
    email *ParsedEmail,
) string {

    text := OriginalMessageText(email)

    sender := "the original sender"

    if len(envelope.From) > 0 {
        sender = envelope.From[0].Addr()
    }

    return fmt.Sprintf(
        "\n\n---------- Original message ----------\n\n"+
            "On %s, %s wrote:\n\n"+
            "%s\n\n"+
            "-------- End original message --------\n",
        envelope.Date.Format("2006-01-02 15:04 MST"),
        sender,
        text,
    )
}

func ValidMessageID(id string) bool {

    if len(id) == 0 ||
        len(id) > 512 ||
        !strings.Contains(id, "@") {

        return false
    }

    for _, character := range id {

        if character <= 32 ||
            character >= 127 ||
            character == '<' ||
            character == '>' {

            return false
        }
    }

    return true
}

func ReplyThread(
    envelope *imap.Envelope,
    email *ParsedEmail,
) ([]string, []string) {

    var inReplyTo []string
    var references []string

    previous := email.References

    // RFC fallback when References is absent.
    if len(previous) == 0 &&
        len(envelope.InReplyTo) == 1 {

        previous = envelope.InReplyTo
    }

    for _, id := range previous {

        if ValidMessageID(id) {
            references = append(references, id)
        }
    }

    // Bound the size of the outgoing References header.
    if len(references) > 99 {
        references = references[len(references)-99:]
    }

    if ValidMessageID(envelope.MessageID) {

        inReplyTo = []string{envelope.MessageID}

        references = append(
            references,
            envelope.MessageID,
        )
    }

    return inReplyTo, references
}

func MarkReplyAnswered(
    client *imapclient.Client,
    target *ReplyTarget,
) error {

    //client, err := ConnectIMAP(config)

    //if err != nil {
    //    return err
    //}

    //defer client.Close()

    return SetMessageFlag(
        client,
        target.Mailbox,
        target.UID,
        target.UIDValidity,
        imap.FlagAnswered,
        true,
    )
}




