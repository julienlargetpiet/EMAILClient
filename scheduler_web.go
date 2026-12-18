package main

import (
    "html/template"
    "log"
    "net/http"
    "time"
)

type ScheduledMessageView struct {
    ID      string
    Subject string
    SendAt  time.Time

    From string
    To   string
    CC   string
    BCC  string

    Email *ParsedEmail
}

func ScheduledHandler(
    scheduler *EmailScheduler,
    origin string,
    tmpl *template.Template,
) http.HandlerFunc {

    return func(
        w http.ResponseWriter,
        r *http.Request,
    ) {

        switch r.Method {

        case http.MethodGet:

            emails := scheduler.List()

            location, err := time.LoadLocation(
                "Europe/Paris",
            )

            if err != nil {

                http.Error(
                    w,
                    "Unable to load timezone",
                    http.StatusInternalServerError,
                )

                return
            }

            for i := range emails {

                emails[i].SendAt =
                    emails[i].SendAt.In(location)
            }

            w.Header().Set(
                "Content-Type",
                "text/html; charset=utf-8",
            )

            if err := tmpl.ExecuteTemplate(
                w,
                "scheduled.html",
                emails,
            ); err != nil {

                log.Println(
                    "Scheduled template rendering failed:",
                    err,
                )
            }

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
                    "Invalid form",
                    http.StatusBadRequest,
                )

                return
            }

            id := r.PostForm.Get("id")

            cancelled, err := scheduler.Cancel(id)
            
            if err != nil {
            
                log.Println("Scheduled email cancellation failed:", err)
            
                http.Error(
                    w,
                    "Unable to cancel scheduled email",
                    http.StatusInternalServerError,
                )
            
                return
            }

            if !cancelled {

                http.Error(
                    w,
                    "Email is no longer pending",
                    http.StatusConflict,
                )

                return
            }

            http.Redirect(
                w,
                r,
                "/scheduled",
                http.StatusSeeOther,
            )

        default:

            w.Header().Set("Allow", "GET, POST")

            http.Error(
                w,
                "Method not allowed",
                http.StatusMethodNotAllowed,
            )
        }
    }
}

func ScheduledMessageHandler(
    scheduler *EmailScheduler,
    tmpl *template.Template,
) http.HandlerFunc {

    return func(
        w http.ResponseWriter,
        r *http.Request,
    ) {

        if r.Method != http.MethodGet {

            w.Header().Set("Allow", "GET")

            http.Error(
                w,
                "Method not allowed",
                http.StatusMethodNotAllowed,
            )

            return
        }

        id := r.URL.Query().Get("id")

        scheduled, exists := scheduler.Get(id)

        if !exists {

            http.Error(
                w,
                "Email is no longer scheduled",
                http.StatusNotFound,
            )

            return
        }

        email, err := ParseEmail(
            scheduled.Composed.SentRaw,
        )

        if err != nil {

            log.Println(
                "Scheduled email parsing failed:",
                err,
            )

            http.Error(
                w,
                "Unable to parse scheduled email",
                http.StatusInternalServerError,
            )

            return
        }

        location, err := time.LoadLocation(
            "Europe/Paris",
        )

        if err != nil {

            http.Error(
                w,
                "Unable to load timezone",
                http.StatusInternalServerError,
            )

            return
        }

        view := ScheduledMessageView{
            ID:      scheduled.ID,
            Subject: scheduled.Subject,
            SendAt:  scheduled.SendAt.In(location),
        
            From: scheduled.Composed.EnvelopeFrom,
            To:   scheduled.Content.To,
            CC:   scheduled.Content.CC,
            BCC:  scheduled.Content.BCC,
        
            Email: email,
        }

        w.Header().Set(
            "Content-Type",
            "text/html; charset=utf-8",
        )

        if err := tmpl.ExecuteTemplate(
            w,
            "scheduled_message.html",
            view,
        ); err != nil {

            log.Println(
                "Scheduled message rendering failed:",
                err,
            )
        }
    }
}




