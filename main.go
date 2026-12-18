package main

import (
    "html/template"
    "log"
    "net/http"
    "os"
    "time"
    "strconv"
    "context"
    "errors"
    "os/signal"
    "syscall"

    "github.com/joho/godotenv"
    "github.com/emersion/go-imap/v2"
)

func main() {

    if err := godotenv.Load(); err != nil {
        log.Fatal("Error loading .env file: ", err)
    }

    imapConfig := IMAPConfig{
        Host:     os.Getenv("IMAP_HOST"),
        Port:     os.Getenv("IMAP_PORT"),
        User:     os.Getenv("IMAP_USER"),
        Password: os.Getenv("IMAP_PASSWORD"),
    }

    if imapConfig.Host == "" ||
        imapConfig.Port == "" ||
        imapConfig.User == "" ||
        imapConfig.Password == "" {
        log.Fatal("Missing IMAP environment variables")
    }

    smtpConfig := SMTPConfig{
        Host:     os.Getenv("SMTP_HOST"),
        Port:     os.Getenv("SMTP_PORT"),
        User:     os.Getenv("SMTP_USER"),
        Password: os.Getenv("SMTP_PASSWORD"),
    }

    if smtpConfig.Host == "" ||
        smtpConfig.Port == "" ||
        smtpConfig.User == "" ||
        smtpConfig.Password == "" {
        log.Fatal("Missing SMTP environment variables")
    }

    webUser := os.Getenv("WEB_USER")
    webPassword := os.Getenv("WEB_PASSWORD")
    
    if webUser == "" || webPassword == "" {
        log.Fatal("Missing web authentication credentials")
    }
    
    webOrigin := os.Getenv("WEB_ORIGIN")
    
    if webOrigin == "" {
        log.Fatal("Missing WEB_ORIGIN")
    }
    
    secureCookie, err := strconv.ParseBool(
        os.Getenv("WEB_COOKIE_SECURE"),
    )
    
    if err != nil {
        log.Fatal("Invalid WEB_COOKIE_SECURE")
    }

    imapPool := NewIMAPPool(
        imapConfig,
        3,
    )
    
    defer imapPool.Close()

    scheduler := NewEmailScheduler(
        "/var/lib/emailclient/scheduled.json",
    )
    
    if err := scheduler.Load(); err != nil {
    
        log.Fatal(
            "Scheduler initialization failed: ",
            err,
        )
    }


    auth := NewAuth(
        webUser,
        webPassword,
        webOrigin,
        secureCookie,
    )

    tmpl, err := template.New("root").
        Funcs(template.FuncMap{
            "hasFlag": HasFlag,
        }).
        ParseGlob("templates/*.html")

    if err != nil {
        log.Fatal("Template parsing failed: ", err)
    }

    mux := http.NewServeMux()
    
    mux.HandleFunc(
        "/login",
        auth.LoginHandler(tmpl),
    )
    
    mux.HandleFunc(
        "/logout",
        auth.RequireAuth(auth.LogoutHandler),
    )
    
    mux.HandleFunc(
        "/inbox",
        auth.RequireAuth(
            InboxHandler(imapPool, tmpl),
        ),
    )

    mux.HandleFunc(
        "/message",
        auth.RequireAuth(
            MessageHandler(
                imapPool,
                tmpl,
                MessageFull,
            ),
        ),
    )
    
    mux.HandleFunc(
        "/message/html",
        auth.RequireAuth(
            MessageHandler(
                imapPool,
                tmpl,
                MessageHTML,
            ),
        ),
    )
    
    mux.HandleFunc(
        "/message/attachment",
        auth.RequireAuth(
            MessageHandler(
                imapPool,
                tmpl,
                MessageAttachment,
            ),
        ),
    )

    mux.HandleFunc(
        "/message/preview",
        auth.RequireAuth(
            MessageHandler(
                imapPool,
                tmpl,
                MessagePreview,
            ),
        ),
    )

    mux.HandleFunc(
        "/message/seen",
        auth.RequireAuth(
            MessageFlagHandler(
                imapPool,
                webOrigin,
                imap.FlagSeen,
            ),
        ),
    )

    mux.HandleFunc(
        "/message/flagged",
        auth.RequireAuth(
            MessageFlagHandler(
                imapPool,
                webOrigin,
                imap.FlagFlagged,
            ),
        ),
    )

    mux.HandleFunc(
        "/message/move",
        auth.RequireAuth(
            MessageMoveHandler(
                imapPool,
                webOrigin,
            ),
        ),
    )

    mux.HandleFunc(
        "/message/delete",
        auth.RequireAuth(
            MessageDeleteHandler(
                imapPool,
                webOrigin,
            ),
        ),
    )

    mux.HandleFunc(
        "/message/bulk",
        auth.RequireAuth(
            MessageBulkHandler(
                imapPool,
                webOrigin,
            ),
        ),
    )


    mux.HandleFunc(
        "/compose",
        auth.RequireAuth(
            ComposeHandler(
                smtpConfig,
                imapPool,
                webOrigin,
                tmpl,
                scheduler,
            ),
        ),
    )


    mux.HandleFunc(
        "/mailboxes",
        auth.RequireAuth(
            MailboxManagementHandler(
                imapPool,
                webOrigin,
                tmpl,
            ),
        ),
    )

    mux.Handle(
        "/static/",
        http.StripPrefix(
            "/static/",
            http.FileServer(
                http.Dir("static"),
            ),
        ),
    )

    mux.HandleFunc(
        "/scheduled",
        auth.RequireAuth(
            ScheduledHandler(
                scheduler,
                webOrigin,
                tmpl,
            ),
        ),
    )

    mux.HandleFunc(
        "/scheduled/message",
        auth.RequireAuth(
            ScheduledMessageHandler(
                scheduler,
                tmpl,
            ),
        ),
    )

    server := &http.Server{
        Addr:              "127.0.0.1:8084",
        Handler:           mux,
    
        ReadHeaderTimeout: 5 * time.Second,
        ReadTimeout:       120 * time.Second,
        WriteTimeout:      180 * time.Second,
        IdleTimeout:       60 * time.Second,
    
        MaxHeaderBytes:    32 * 1024,
    }

    // ==========================================
    // Graceful shutdown
    // ==========================================
    
    ctx, stop := signal.NotifyContext(
        context.Background(),
        os.Interrupt,
        syscall.SIGTERM,
    )
    
    //defer stop()
   
    // ==========================================
    // Start the email scheduler
    // ==========================================
    
    schedulerDone := make(chan struct{})
    
    go func() {
    
        defer close(schedulerDone)
    
        log.Println("Email scheduler started")
    
        scheduler.Run(
            ctx,
            func(
                ctx context.Context,
                email *ScheduledEmail,
            ) error {
    
                return SendScheduledEmail(
                    ctx,
                    smtpConfig,
                    imapPool,
                    email,
                )
            },
        )
    
        log.Println("Email scheduler stopped")
    
    }()
    
    defer func() {
    
        stop()
    
        <-schedulerDone
    
    }()

    
    // Start the HTTP server.
    
    serverErrors := make(chan error, 1)
    
    go func() {
    
        log.Println(
            "EMAILClient listening on http://127.0.0.1:8084",
        )
    
        serverErrors <- server.ListenAndServe()
    
    }()
    
    
    // Wait for a shutdown signal or server failure.
    
    select {
    
    case err := <-serverErrors:
    
        if err != nil &&
            !errors.Is(err, http.ErrServerClosed) {
    
            log.Println("HTTP server failed:", err)
    
        }
    
        return
    
    case <-ctx.Done():
    
        log.Println("Shutdown signal received")
    
    }
    
    
    // Restore default signal behavior.
    
    stop()
    
    
    // Give active HTTP requests time to finish.
    
    shutdownCtx, cancel := context.WithTimeout(
        context.Background(),
        30*time.Second,
    )
    
    defer cancel()
    
    if err := server.Shutdown(shutdownCtx); err != nil {
    
        log.Println("Graceful shutdown failed:", err)
    
        server.Close()
    
    }
    
    log.Println("HTTP server stopped")



}



