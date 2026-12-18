package main

import (
    "context"
    "crypto/rand"
    "encoding/hex"
    "fmt"
    "log"
    "sync"
    "time"
    "sort"
    "bytes"
)


type EmailScheduler struct {
    mutex  sync.Mutex
    emails map[string]*ScheduledEmail
}

type ScheduledEmail struct {
    ID       string
    SendAt   time.Time
    Subject  string
    Composed *ComposedEmail
    Reply    *ReplyTarget

    Content ScheduledContent

    Revision uint64
}

type ScheduledEmailView struct {
    ID         string
    SendAt     time.Time
    Subject    string
    Recipients []string
}

type ScheduledContent struct {
    To     string
    CC     string
    BCC    string
    Text   string
    Format string

    InReplyTo  []string
    References []string
}

func NewEmailScheduler() *EmailScheduler {

    return &EmailScheduler{
        emails: make(map[string]*ScheduledEmail),
    }
}

func (s *EmailScheduler) Schedule(
    composed *ComposedEmail,
    sendAt time.Time,
    subject string,
    reply *ReplyTarget,
    content ScheduledContent,
) (string, error) {

    if composed == nil {
        return "", fmt.Errorf("Missing composed email")
    }

    if !sendAt.After(time.Now()) {
        return "", fmt.Errorf("Scheduled date must be in the future")
    }

    var randomBytes [16]byte

    if _, err := rand.Read(randomBytes[:]); err != nil {
        return "", err
    }

    id := hex.EncodeToString(randomBytes[:])

    email := &ScheduledEmail{
        ID:       id,
        SendAt:   sendAt.UTC(),
        Subject:  subject,
        Composed: composed,
        Reply:    reply,
        Content: content,
    }

    s.mutex.Lock()
    defer s.mutex.Unlock()

    s.emails[id] = email

    return id, nil
}

func (s *EmailScheduler) Cancel(id string) bool {

    s.mutex.Lock()
    defer s.mutex.Unlock()

    if _, exists := s.emails[id]; !exists {
        return false
    }

    delete(s.emails, id)

    return true
}

func (s *EmailScheduler) TakeDueEmail(
    now time.Time,
) *ScheduledEmail {

    s.mutex.Lock()
    defer s.mutex.Unlock()

    var next *ScheduledEmail

    for _, email := range s.emails {

        if email.SendAt.After(now) {
            continue
        }

        if next == nil ||
            email.SendAt.Before(next.SendAt) {

            next = email
        }
    }

    if next != nil {

        delete(s.emails, next.ID)
    }

    return next
}


func (s *EmailScheduler) Run(
    ctx context.Context,
    send func(context.Context, *ScheduledEmail) error,
) {

    ticker := time.NewTicker(time.Second)

    defer ticker.Stop()

    for {

        select {

        case <-ctx.Done():

            return

        case <-ticker.C:

            for {

                if ctx.Err() != nil {
                    return
                }

                email := s.TakeDueEmail(time.Now())

                if email == nil {
                    break
                }

                if err := send(ctx, email); err != nil {

                    log.Printf(
                        "[SCHEDULER] Email %s submission failed: %v",
                        email.ID,
                        err,
                    )

                    continue
                }

                log.Printf(
                    "[SCHEDULER] Email %s successfully submitted",
                    email.ID,
                )
            }
        }
    }
}

func (s *EmailScheduler) List() []ScheduledEmailView {

    s.mutex.Lock()

    emails := make(
        []ScheduledEmailView,
        0,
        len(s.emails),
    )

    for _, email := range s.emails {

        emails = append(
            emails,
            ScheduledEmailView{
                ID:      email.ID,
                SendAt:  email.SendAt,
                Subject: email.Subject,

                Recipients: append(
                    []string(nil),
                    email.Composed.Recipients...,
                ),
            },
        )
    }

    s.mutex.Unlock()

    sort.Slice(emails, func(i, j int) bool {

        return emails[i].SendAt.Before(
            emails[j].SendAt,
        )
    })

    return emails
}

func SendScheduledEmail(
    ctx context.Context,
    smtpConfig SMTPConfig,
    pool *IMAPPool,
    email *ScheduledEmail,
) error {

    if err := ctx.Err(); err != nil {
        return err
    }

    err := SendMail(
        smtpConfig,
        email.Composed.EnvelopeFrom,
        email.Composed.Recipients,
        bytes.NewReader(email.Composed.Raw),
    )

    if err != nil {
        return fmt.Errorf(
            "SMTP submission failed: %w",
            err,
        )
    }

    // SMTP submission succeeded.

    client, err := pool.Acquire(ctx)

    if err != nil {

        log.Println(
            "[SCHEDULER] Email submitted but IMAP acquisition failed:",
            err,
        )

        return nil
    }

    reusable := true

    defer func() {
        pool.Release(client, reusable)
    }()

    if err := SaveSentCopy(
        client,
        email.Composed.SentRaw,
    ); err != nil {

        reusable = false

        log.Println(
            "[SCHEDULER] Saving Sent copy failed:",
            err,
        )

        return nil
    }

    if email.Reply != nil {

        switch email.Reply.Mode {

        case "reply", "reply-all":

            if err := MarkReplyAnswered(
                client,
                email.Reply,
            ); err != nil {

                reusable = false

                log.Println(
                    "[SCHEDULER] Marking original as answered failed:",
                    err,
                )
            }

        case "draft":

            if err := DeleteStoredDraft(
                client,
                email.Reply,
            ); err != nil {

                reusable = false

                log.Println(
                    "[SCHEDULER] Draft cleanup failed:",
                    err,
                )
            }
        }
    }

    return nil
}

func (s *EmailScheduler) Get(
    id string,
) (*ScheduledEmail, bool) {

    s.mutex.Lock()
    defer s.mutex.Unlock()

    email, exists := s.emails[id]

    return email, exists
}

func (s *EmailScheduler) Update(
    previous *ScheduledEmail,
    composed *ComposedEmail,
    sendAt time.Time,
    subject string,
    content ScheduledContent,
) error {

    if previous == nil || composed == nil {
        return fmt.Errorf("Missing scheduled email")
    }

    if !sendAt.After(time.Now()) {
        return fmt.Errorf("Scheduled date must be in the future")
    }

    s.mutex.Lock()
    defer s.mutex.Unlock()

    current, exists := s.emails[previous.ID]

    if !exists {
        return fmt.Errorf("Email is no longer scheduled")
    }

    if current != previous {
        return fmt.Errorf("Scheduled email has already been modified")
    }

    s.emails[previous.ID] = &ScheduledEmail{
        ID:       previous.ID,
        SendAt:   sendAt.UTC(),
        Subject:  subject,
        Composed: composed,
        Reply:    previous.Reply,
        Content:  content,
        Revision: previous.Revision + 1,
    }

    return nil
}




