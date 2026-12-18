package main

import (
    "context"
    "crypto/rand"
    "encoding/hex"
    "encoding/json"
    "errors"
    "os"
    "path/filepath"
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
    filePath string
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

func NewEmailScheduler(filePath string) *EmailScheduler {

    return &EmailScheduler{
        emails: make(map[string]*ScheduledEmail),
        filePath: filePath,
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
    
    if err := WriteScheduledEmails(
        s.filePath,
        s.emails,
    ); err != nil {
    
        // Roll back the insertion.
    
        delete(s.emails, id)
    
        return "", fmt.Errorf(
            "Scheduled email persistence failed: %w",
            err,
        )
    }
    
    return id, nil
}

func (s *EmailScheduler) Cancel(id string) (bool, error) {

    s.mutex.Lock()
    defer s.mutex.Unlock()

    email, exists := s.emails[id]

    if !exists {
        return false, nil
    }

    delete(s.emails, id)

    if err := WriteScheduledEmails(
        s.filePath,
        s.emails,
    ); err != nil {

        s.emails[id] = email

        return false, err
    }

    return true, nil
}

func (s *EmailScheduler) TakeDueEmail(
    now time.Time,
) (*ScheduledEmail, error) {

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

    if next == nil {
        return nil, nil
    }

    delete(s.emails, next.ID)

    if err := WriteScheduledEmails(
        s.filePath,
        s.emails,
    ); err != nil {

        s.emails[next.ID] = next

        return nil, err
    }

    return next, nil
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

                email, err := s.TakeDueEmail(time.Now())
                
                if err != nil {
                
                    log.Println(
                        "[SCHEDULER] Persistence failed:",
                        err,
                    )
                
                    break
                }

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
    
    if err := WriteScheduledEmails(
        s.filePath,
        s.emails,
    ); err != nil {
    
        // Restore the previous version.
    
        s.emails[previous.ID] = previous
    
        return fmt.Errorf(
            "Scheduled email update persistence failed: %w",
            err,
        )
    }
    
    return nil
}

func (s *EmailScheduler) Load() error {

    data, err := os.ReadFile(s.filePath)

    if errors.Is(err, os.ErrNotExist) {
        return nil
    }

    if err != nil {
        return fmt.Errorf(
            "Reading scheduled emails failed: %w",
            err,
        )
    }

    var emails map[string]*ScheduledEmail

    if err := json.Unmarshal(data, &emails); err != nil {

        return fmt.Errorf(
            "Decoding scheduled emails failed: %w",
            err,
        )
    }

    if emails == nil {
        return fmt.Errorf("Invalid scheduled email storage")
    }

    for id, email := range emails {

        if email == nil ||
            email.Composed == nil ||
            email.ID != id ||
            email.SendAt.IsZero() {

            return fmt.Errorf("Invalid scheduled email: %s", id)
        }
    }

    s.emails = emails

    log.Printf(
        "[SCHEDULER] Loaded %d scheduled emails",
        len(emails),
    )

    return nil
}

func WriteScheduledEmails(
    filePath string,
    emails map[string]*ScheduledEmail,
) error {

    data, err := json.Marshal(emails)

    if err != nil {
        return fmt.Errorf(
            "Encoding scheduled emails failed: %w",
            err,
        )
    }

    directory := filepath.Dir(filePath)

    temporary, err := os.CreateTemp(
        directory,
        "scheduled-*.tmp",
    )

    if err != nil {
        return err
    }

    defer os.Remove(temporary.Name())

    if _, err := temporary.Write(data); err != nil {

        temporary.Close()
        return err
    }

    if err := temporary.Sync(); err != nil {

        temporary.Close()
        return err
    }

    if err := temporary.Close(); err != nil {
        return err
    }

    return os.Rename(
        temporary.Name(),
        filePath,
    )
}





