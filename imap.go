package main

import (
	"crypto/tls"
	"fmt"
	"net"
    "sort"
    "errors"
    "strings"
    "time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

var (
    ErrUIDValidityChanged = errors.New("mailbox UID validity changed")
    ErrMessageNotFound    = errors.New("message not found")
    ErrMailboxNotFound    = errors.New("mailbox not found")
    ErrMessageTooLarge    = errors.New("message too large")
)

const MaxMessageSize = 25 * 1024 * 1024

type MessagePage struct {
    Messages    []*imapclient.FetchMessageBuffer
    Total       int
    UIDValidity uint32
}

type IMAPConfig struct {
	Host     string
	Port     string
	User     string
	Password string
}

func ConnectIMAP(config IMAPConfig) (*imapclient.Client, error) {

    defer LogDuration("ConnectIMAP", time.Now())

	addr := net.JoinHostPort(config.Host, config.Port)

	client, err := imapclient.DialTLS(addr, &imapclient.Options{
		TLSConfig: &tls.Config{
			ServerName: config.Host,
			MinVersion: tls.VersionTLS12,
		},
	})

	if err != nil {
		return nil, fmt.Errorf("IMAP connection failed: %w", err)
	}

	if err := client.Login(config.User, config.Password).Wait(); err != nil {
		client.Close()
		return nil, fmt.Errorf("IMAP authentication failed: %w", err)
	}

	return client, nil
}

func ListMailboxes(client *imapclient.Client) ([]*imap.ListData, error) {

    defer LogDuration("ListMailboxes", time.Now())

    mailboxes, err := client.List(
        "",  // Reference name: use the default mailbox namespace context
        "*", // Wildcard pattern: match mailboxes at all hierarchy levels
        nil, // No additional LIST options
    ).Collect()

	if err != nil {
		return nil, fmt.Errorf("IMAP mailbox listing failed: %w", err)
	}

	return mailboxes, nil
}

func FetchMessage(
    client *imapclient.Client,
    mailbox string,
    uid imap.UID,
    expectedUIDValidity uint32,
) (*imapclient.FetchMessageBuffer, []byte, error) {

    defer LogDuration("FetchMessage", time.Now())

    if uid == 0 || expectedUIDValidity == 0 {
        return nil, nil, fmt.Errorf("Invalid message identifier")
    }

    selected, err := client.Select(mailbox, &imap.SelectOptions{
        ReadOnly: true,
    }).Wait()

    if err != nil {

        var imapErr *imap.Error

        if errors.As(err, &imapErr) &&
            imapErr.Code == imap.ResponseCodeNonExistent {

            return nil, nil, ErrMailboxNotFound
        }

        return nil, nil, fmt.Errorf(
            "IMAP mailbox selection failed: %w", err,
        )
    }

    if selected.UIDValidity != expectedUIDValidity {
        return nil, nil, ErrUIDValidityChanged
    }

    uidSet := imap.UIDSetNum(uid)

    section := &imap.FetchItemBodySection{
        Peek: true,
        Partial: &imap.SectionPartial{
            Offset: 0,
            Size:   MaxMessageSize + 1,
        },
    }

    options := &imap.FetchOptions{
        UID:          true,
        Envelope:     true,
        Flags:        true,
        InternalDate: true,
        RFC822Size:   true,

        BodySection: []*imap.FetchItemBodySection{
            section,
        },
    }

    messages, err := client.Fetch(uidSet, options).Collect()

    if err != nil {
        return nil, nil, fmt.Errorf(
            "IMAP message retrieval failed: %w", err,
        )
    }

    if len(messages) == 0 {
        return nil, nil, ErrMessageNotFound
    }

    msg := messages[0]

    raw := msg.FindBodySection(section)

    if raw == nil {
        return nil, nil, fmt.Errorf("Message body not found")
    }

    if len(raw) > MaxMessageSize ||
        msg.RFC822Size > MaxMessageSize {

        return nil, nil, ErrMessageTooLarge
    }

    return msg, raw, nil
}


func SetMessageFlags(
    client *imapclient.Client,
    mailbox string,
    uids []imap.UID,
    expectedUIDValidity uint32,
    flag imap.Flag,
    enabled bool,
) error {

    if mailbox == "" ||
        !ValidUIDs(uids) ||
        expectedUIDValidity == 0 {
    
        return fmt.Errorf("Invalid message identifiers")
    }


    selected, err := client.Select(
        mailbox,
        &imap.SelectOptions{
            ReadOnly: false,
        },
    ).Wait()

    if err != nil {

        var imapErr *imap.Error

        if errors.As(err, &imapErr) &&
            imapErr.Code == imap.ResponseCodeNonExistent {

            return ErrMailboxNotFound
        }

        return fmt.Errorf(
            "IMAP mailbox selection failed: %w",
            err,
        )
    }

    if selected.UIDValidity != expectedUIDValidity {
        return ErrUIDValidityChanged
    }

    operation := imap.StoreFlagsDel

    if enabled {
        operation = imap.StoreFlagsAdd
    }

    uidSet := imap.UIDSetNum(uids...)

    flags := &imap.StoreFlags{
        Op:     operation,
        Silent: true,
        Flags:  []imap.Flag{flag},
    }

    return client.Store(
        uidSet,
        flags,
        nil,
    ).Close()
}

func SetMessageFlag(
    client *imapclient.Client,
    mailbox string,
    uid imap.UID,
    expectedUIDValidity uint32,
    flag imap.Flag,
    enabled bool,
) error {

    return SetMessageFlags(
        client,
        mailbox,
        []imap.UID{uid},
        expectedUIDValidity,
        flag,
        enabled,
    )
}

func MoveMessages(
    client *imapclient.Client,
    source string,
    destination string,
    uids []imap.UID,
    expectedUIDValidity uint32,
) (*imapclient.MoveData, error) {

    if !ValidUIDs(uids) || expectedUIDValidity == 0 {
        return nil, fmt.Errorf("Invalid message identifiers")
    }

    if source == "" ||
        destination == "" ||
        source == destination {

        return nil, fmt.Errorf("Invalid mailbox")
    }

    caps := client.Caps()

    if !caps.Has(imap.CapMove) &&
        !caps.Has(imap.CapIMAP4rev2) {

        return nil, fmt.Errorf("IMAP MOVE is not supported")
    }

    selected, err := client.Select(
        source,
        &imap.SelectOptions{
            ReadOnly: false,
        },
    ).Wait()

    if err != nil {

        var imapErr *imap.Error

        if errors.As(err, &imapErr) &&
            imapErr.Code == imap.ResponseCodeNonExistent {

            return nil, ErrMailboxNotFound
        }

        return nil, fmt.Errorf(
            "IMAP mailbox selection failed: %w",
            err,
        )
    }

    if selected.UIDValidity != expectedUIDValidity {
        return nil, ErrUIDValidityChanged
    }

    if selected.ReadOnly {
        return nil, fmt.Errorf("Mailbox is read-only")
    }

    uidSet := imap.UIDSetNum(uids...)

    return client.Move(
        uidSet,
        destination,
    ).Wait()
}

func MoveMessage(
    client *imapclient.Client,
    source string,
    destination string,
    uid imap.UID,
    expectedUIDValidity uint32,
) (*imapclient.MoveData, error) {

    return MoveMessages(
        client,
        source,
        destination,
        []imap.UID{uid},
        expectedUIDValidity,
    )
}

func DeleteMessages(
    client *imapclient.Client,
    mailbox string,
    uids []imap.UID,
    expectedUIDValidity uint32,
) error {

    if mailbox == "" ||
        !ValidUIDs(uids) ||
        expectedUIDValidity == 0 {

        return fmt.Errorf("Invalid message identifier")
    }

    caps := client.Caps()

    if !caps.Has(imap.CapUIDPlus) &&
        !caps.Has(imap.CapIMAP4rev2) {

        return fmt.Errorf("UID EXPUNGE is not supported")
    }

    selected, err := client.Select(
        mailbox,
        &imap.SelectOptions{
            ReadOnly: false,
        },
    ).Wait()

    if err != nil {

        var imapErr *imap.Error

        if errors.As(err, &imapErr) &&
            imapErr.Code == imap.ResponseCodeNonExistent {

            return ErrMailboxNotFound
        }

        return fmt.Errorf(
            "IMAP mailbox selection failed: %w",
            err,
        )
    }

    if selected.UIDValidity != expectedUIDValidity {
        return ErrUIDValidityChanged
    }

    if selected.ReadOnly {
        return fmt.Errorf("Mailbox is read-only")
    }

    uidSet := imap.UIDSetNum(uids...)

    flags := &imap.StoreFlags{
        Op:     imap.StoreFlagsAdd,
        Silent: true,
        Flags:  []imap.Flag{imap.FlagDeleted},
    }

    err = client.Store(
        uidSet,
        flags,
        nil,
    ).Close()

    if err != nil {

        return fmt.Errorf(
            "Unable to mark message for deletion: %w",
            err,
        )
    }

    err = client.UIDExpunge(uidSet).Close()

    if err != nil {

        return fmt.Errorf(
            "Unable to expunge message: %w",
            err,
        )
    }

    return nil
}

func DeleteMessage(
    client *imapclient.Client,
    mailbox string,
    uid imap.UID,
    expectedUIDValidity uint32,
) error {

    return DeleteMessages(
        client,
        mailbox,
        []imap.UID{uid},
        expectedUIDValidity,
    )
}

func CreateMailbox(
    client *imapclient.Client,
    mailbox string,
) error {

    if err := client.Create(mailbox, nil).Wait(); err != nil {
        return fmt.Errorf("IMAP mailbox creation failed: %w", err)
    }

    return nil
}

func RenameMailbox(
    client *imapclient.Client,
    oldName string,
    newName string,
) error {

    if err := client.Rename(oldName, newName, nil).Wait(); err != nil {
        return fmt.Errorf("IMAP mailbox rename failed: %w", err)
    }

    return nil
}

func DeleteMailbox(
    client *imapclient.Client,
    mailbox string,
) error {

    if err := client.Delete(mailbox).Wait(); err != nil {
        return fmt.Errorf("IMAP mailbox deletion failed: %w", err)
    }

    return nil
}


//func SubscribeMailbox(
//    client *imapclient.Client,
//    mailbox string,
//    enabled bool,
//) error {
//
//    var err error
//
//    if enabled {
//        err = client.Subscribe(mailbox).Wait()
//    } else {
//        err = client.Unsubscribe(mailbox).Wait()
//    }
//
//    if err != nil {
//        return fmt.Errorf("IMAP mailbox subscription failed: %w", err)
//    }
//
//    return nil
//}

func AppendMessage(
    client *imapclient.Client,
    mailbox string,
    raw []byte,
    flags []imap.Flag,
) (*imap.AppendData, error) {

    options := &imap.AppendOptions{
        Flags: flags,
    }

    command := client.Append(
        mailbox,
        int64(len(raw)),
        options,
    )

    _, writeErr := command.Write(raw)

    closeErr := command.Close()

    if writeErr != nil {
        return nil, fmt.Errorf(
            "IMAP message write failed: %w",
            writeErr,
        )
    }

    if closeErr != nil {
        return nil, fmt.Errorf(
            "IMAP append closing failed: %w",
            closeErr,
        )
    }

    data, err := command.Wait()

    if err != nil {
        return nil, fmt.Errorf(
            "IMAP message append failed: %w",
            err,
        )
    }

    return data, nil
}

func FindMailboxesByAttribute(
    client *imapclient.Client,
    attribute imap.MailboxAttr,
) ([]string, error) {

    mailboxes, err := ListMailboxes(client)

    if err != nil {
        return nil, err
    }

    var matches []string

    // Collect all mailboxes advertising the requested attribute.
    for _, mailbox := range mailboxes {

        for _, attr := range mailbox.Attrs {

            if attr == attribute {
                matches = append(matches, mailbox.Mailbox)
                break
            }
        }
    }

    return matches, nil
}

func SearchMessages(
    client *imapclient.Client,
    mailbox string,
    criteria imap.SearchCriteria,
    offset int,
    limit int,
) (*MessagePage, error) {

    defer LogDuration("SearchMessages", time.Now())

    if offset < 0 || limit <= 0 {
        return nil, fmt.Errorf("Invalid pagination parameters")
    }

    selected, err := client.Select(mailbox, &imap.SelectOptions{
        ReadOnly: true,
    }).Wait()

    if err != nil {
        return nil, fmt.Errorf("IMAP mailbox selection failed: %w", err)
    }

    result, err := client.UIDSearch(&criteria, nil).Wait()

    if err != nil {
        return nil, fmt.Errorf("IMAP search failed: %w", err)
    }

    uids := result.AllUIDs()

    page := &MessagePage{
        Total:       len(uids),
        UIDValidity: selected.UIDValidity,
    }

    if offset >= len(uids) {
        return page, nil
    }

    sort.Slice(uids, func(i, j int) bool {
        return uids[i] > uids[j]
    })

    count := limit

    if count > len(uids)-offset {
        count = len(uids)-offset
    }

    pageUIDs := uids[offset : offset+count]

    uidSet := imap.UIDSetNum(pageUIDs...)

    // Request only message metadata.
    options := &imap.FetchOptions{
        UID:          true,
        Envelope:     true,
        Flags:        true,
        InternalDate: true,
        RFC822Size:   true,
    }

    messages, err := client.Fetch(uidSet, options).Collect()

    if err != nil {
        return nil, fmt.Errorf("IMAP message retrieval failed: %w", err)
    }

    sort.Slice(messages, func(i, j int) bool {
        return messages[i].UID > messages[j].UID
    })

    page.Messages = messages

    return page, nil
}

func HasFlag(flags []imap.Flag, flag string) bool {

    for _, existingFlag := range flags {

        if strings.EqualFold(
            string(existingFlag),
            flag,
        ) {

            return true
        }
    }

    return false
}

func ListMoveDestinations(
    client *imapclient.Client,
    source string,
) ([]string, error) {

    mailboxes, err := ListMailboxes(client)

    if err != nil {
        return nil, err
    }

    destinations := []string{}

    for _, mailbox := range mailboxes {

        // Do not propose moving into the same mailbox.
        if mailbox.Mailbox == source {
            continue
        }

        // INBOX is case-insensitive in IMAP.
        // indeed in imap inbox is case-insensitive and must be preserved RFC 9051
        if strings.EqualFold(source, "INBOX") &&
            strings.EqualFold(mailbox.Mailbox, "INBOX") {

            continue
        }

        selectable := true

        for _, attr := range mailbox.Attrs {

            if attr == imap.MailboxAttrNoSelect ||
                attr == imap.MailboxAttrNonExistent {

                selectable = false
                break
            }
        }

        if selectable {

            destinations = append(
                destinations,
                mailbox.Mailbox,
            )
        }
    }

    return destinations, nil
}

func FindTrashDestination(
    client *imapclient.Client,
    destinations []string,
) (string, error) {

    mailboxes, err := FindMailboxesByAttribute(
        client,
        imap.MailboxAttrTrash,
    )

    if err != nil {
        return "", err
    }

    if len(mailboxes) != 1 {
        return "", nil
    }

    trash := mailboxes[0]

    for _, destination := range destinations {

        if destination == trash {
            return trash, nil
        }
    }

    return "", nil
}

func IsTrashMailbox(
    client *imapclient.Client,
    mailbox string,
) (bool, error) {

    mailboxes, err := FindMailboxesByAttribute(
        client,
        imap.MailboxAttrTrash,
    )

    if err != nil {
        return false, err
    }

    for _, name := range mailboxes {

        if name == mailbox ||
            (strings.EqualFold(name, "INBOX") &&
                strings.EqualFold(mailbox, "INBOX")) {

            return true, nil
        }
    }

    return false, nil
}

func ValidUIDs(uids []imap.UID) bool {

    if len(uids) == 0 {
        return false
    }

    for _, uid := range uids {

        if uid == 0 {
            return false
        }

    }

    return true
}

func ListMailboxesWithStatus(
    client *imapclient.Client,
) ([]*imap.ListData, error) {

    defer LogDuration("ListMailboxesWithStatus", time.Now())

    caps := client.Caps()

    // Prefer LIST-STATUS when supported.
    if caps.Has(imap.CapListStatus) ||
        caps.Has(imap.CapIMAP4rev2) {

        options := &imap.ListOptions{
            ReturnStatus: &imap.StatusOptions{
                NumUnseen: true,
            },
        }

        return client.List(
            "",
            "*",
            options,
        ).Collect()
    }

    // Fallback for servers without LIST-STATUS.
    mailboxes, err := ListMailboxes(client)

    if err != nil {
        return nil, err
    }

    for _, mailbox := range mailboxes {

        selectable := true

        for _, attr := range mailbox.Attrs {

            if attr == imap.MailboxAttrNoSelect ||
                attr == imap.MailboxAttrNonExistent {

                selectable = false
                break
            }
        }

        if !selectable {
            continue
        }

        status, err := client.Status(
            mailbox.Mailbox,
            &imap.StatusOptions{
                NumUnseen: true,
            },
        ).Wait()

        if err != nil {
            continue
        }

        mailbox.Status = status
    }

    return mailboxes, nil
}

func FetchMailboxPage(
    client *imapclient.Client,
    mailbox string,
    offset int,
    limit int,
) (*MessagePage, error) {

    defer LogDuration("FetchMailboxPage", time.Now())

    if offset < 0 || limit <= 0 {

        return nil, fmt.Errorf(
            "Invalid pagination parameters",
        )
    }

    selected, err := client.Select(
        mailbox,
        &imap.SelectOptions{
            ReadOnly: true,
        },
    ).Wait()

    if err != nil {

        return nil, fmt.Errorf(
            "Mailbox selection failed: %w",
            err,
        )
    }

    total := int(selected.NumMessages)

    page := &MessagePage{
        Total:       total,
        UIDValidity: selected.UIDValidity,
    }

    // Handle empty mailboxes and out-of-range pages.
    if offset >= total {

        return page, nil
    }

    // Compute the sequence number range.
    end := total - offset

    count := limit

    if count > end {
        count = end
    }

    start := end - count + 1

    var seqSet imap.SeqSet

    seqSet.AddRange(
        uint32(start),
        uint32(end),
    )

    options := &imap.FetchOptions{
        UID:          true,
        Envelope:     true,
        Flags:        true,
        InternalDate: true,
        RFC822Size:   true,
    }

    messages, err := client.Fetch(
        seqSet,
        options,
    ).Collect()

    if err != nil {

        return nil, fmt.Errorf(
            "Message retrieval failed: %w",
            err,
        )
    }

    // Display newest messages first.
    sort.Slice(messages, func(i, j int) bool {

        return messages[i].UID > messages[j].UID
    })

    page.Messages = messages

    return page, nil
}

func FetchMessageFlags(
    client *imapclient.Client,
    mailbox string,
    uid imap.UID,
    expectedUIDValidity uint32,
) ([]imap.Flag, error) {

    defer LogDuration("FetchMessageFlags", time.Now())

    if uid == 0 || expectedUIDValidity == 0 {

        return nil, fmt.Errorf("Invalid message identifier")
    }

    selected, err := client.Select(
        mailbox,
        &imap.SelectOptions{
            ReadOnly: true,
        },
    ).Wait()

    if err != nil {

        return nil, fmt.Errorf(
            "IMAP mailbox selection failed: %w",
            err,
        )
    }

    if selected.UIDValidity != expectedUIDValidity {

        return nil, ErrUIDValidityChanged
    }

    uidSet := imap.UIDSetNum(uid)

    options := &imap.FetchOptions{
        UID:   true,
        Flags: true,
    }

    messages, err := client.Fetch(
        uidSet,
        options,
    ).Collect()

    if err != nil {

        return nil, fmt.Errorf(
            "IMAP flag retrieval failed: %w",
            err,
        )
    }

    if len(messages) == 0 {

        return nil, ErrMessageNotFound
    }

    return messages[0].Flags, nil
}

func GetMailboxActions(
    mailboxes []*imap.ListData,
    currentMailbox string,
) (
    destinations []string,
    trashMailbox string,
    isTrash bool,
) {

    trashCount := 0

    for _, item := range mailboxes {

        selectable := true
        isTrashMailbox := false

        for _, attr := range item.Attrs {

            if attr == imap.MailboxAttrNoSelect ||
                attr == imap.MailboxAttrNonExistent {

                selectable = false
                break
            }

            if attr == imap.MailboxAttrTrash {

                isTrashMailbox = true
            }
        }

        if !selectable {
            continue
        }

        isCurrentMailbox :=
            item.Mailbox == currentMailbox ||
            (strings.EqualFold(currentMailbox, "INBOX") &&
                strings.EqualFold(item.Mailbox, "INBOX"))

        if isCurrentMailbox {

            isTrash = isTrashMailbox
            continue
        }

        destinations = append(
            destinations,
            item.Mailbox,
        )

        if isTrashMailbox {

            trashMailbox = item.Mailbox
            trashCount++
        }
    }

    // Only expose an unambiguous Trash destination.
    if trashCount != 1 {

        trashMailbox = ""
    }

    return destinations, trashMailbox, isTrash
}





