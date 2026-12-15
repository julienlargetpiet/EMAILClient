package main

import (
    "fmt"
    "net/mail"
    "strings"

    "github.com/emersion/go-imap/v2"
    "github.com/emersion/go-imap/v2/imapclient"
)


func CheckDraftMailbox(
    client *imapclient.Client,
    mailbox string,
) error {

    mailboxes, err := FindMailboxesByAttribute(
        client,
        imap.MailboxAttrDrafts,
    )

    if err != nil {
        return err
    }

    if len(mailboxes) != 1 ||
        mailboxes[0] != mailbox {

        return fmt.Errorf("Invalid Drafts mailbox")
    }

    return nil
}

func DraftRecipients(addresses []imap.Address) string {

    var recipients []string

    for _, address := range addresses {

        addr := address.Addr()

        if addr == "" {
            continue
        }

        recipient := mail.Address{
            Name:    address.Name,
            Address: addr,
        }

        recipients = append(
            recipients,
            recipient.String(),
        )
    }

    return strings.Join(recipients, ", ")
}

func DraftThreadIDs(ids []string) []string {

    var result []string

    for _, id := range ids {

        if ValidMessageID(id) {
            result = append(result, id)
        }
    }

    if len(result) > 100 {
        result = result[len(result)-100:]
    }

    return result
}

func DeleteStoredDraft(
    client *imapclient.Client,
    target *ReplyTarget,
) error {

    if target == nil || target.Mode != "draft" {

        return fmt.Errorf("Invalid draft target")
    }

    //client, err := ConnectIMAP(config)

    //if err != nil {
    //    return err
    //}

    //defer client.Close()

    if err := CheckDraftMailbox(
        client,
        target.Mailbox,
    ); err != nil {

        return err
    }

    flags, err := FetchMessageFlags(
        client,
        target.Mailbox,
        target.UID,
        target.UIDValidity,
    )

    if err != nil {
        return err
    }

    if !HasFlag(flags, string(imap.FlagDraft)) {

        return fmt.Errorf("Message is not a draft")
    }

    return DeleteMessage(
        client,
        target.Mailbox,
        target.UID,
        target.UIDValidity,
    )
}




