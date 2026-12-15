package main

import (
    "fmt"
    "net/url"
    "strconv"
    "strings"
    "time"
    "unicode"
    "unicode/utf8"

    "github.com/emersion/go-imap/v2"
)

const MaxSearchValueLength = 512

type SearchFilters struct {
    Query   string
    From    string
    To      string
    Subject string
    Body    string

    StartDate string
    EndDate   string

    ReadStatus string

    Starred  bool
    Answered bool
}

func ParseSearchFilters(
    values url.Values,
) (SearchFilters, error) {

    filters := SearchFilters{
        Query: strings.TrimSpace(
            values.Get("q"),
        ),
        From: strings.TrimSpace(
            values.Get("from"),
        ),
        To: strings.TrimSpace(
            values.Get("to"),
        ),
        Subject: strings.TrimSpace(
            values.Get("subject"),
        ),
        Body: strings.TrimSpace(
            values.Get("body"),
        ),

        StartDate: values.Get("start_date"),
        EndDate:   values.Get("end_date"),

        ReadStatus: values.Get("read_status"),

        Starred:  values.Get("starred") == "true",
        Answered: values.Get("answered") == "true",
    }

    fields := []string{
        filters.Query,
        filters.From,
        filters.To,
        filters.Subject,
        filters.Body,
        filters.StartDate,
        filters.EndDate,
    }

    for _, value := range fields {

        if len(value) > MaxSearchValueLength ||
            !utf8.ValidString(value) {

            return filters, fmt.Errorf(
                "Invalid search value",
            )
        }

        for _, character := range value {

            if unicode.IsControl(character) {

                return filters, fmt.Errorf(
                    "Invalid search character",
                )
            }
        }
    }

    switch filters.ReadStatus {

    case "", "read", "unread":

    default:

        return filters, fmt.Errorf(
            "Invalid read status",
        )
    }

    return filters, nil
}

func (filters SearchFilters) Criteria() (
    imap.SearchCriteria,
    error,
) {

    criteria := imap.SearchCriteria{}

    if filters.Query != "" {

        criteria.Text = []string{
            filters.Query,
        }
    }

    headers := []struct {
        Key   string
        Value string
    }{
        {"From", filters.From},
        {"To", filters.To},
        {"Subject", filters.Subject},
    }

    for _, header := range headers {

        if header.Value == "" {
            continue
        }

        criteria.Header = append(
            criteria.Header,
            imap.SearchCriteriaHeaderField{
                Key:   header.Key,
                Value: header.Value,
            },
        )
    }

    if filters.Body != "" {

        criteria.Body = []string{
            filters.Body,
        }
    }

    if filters.StartDate != "" {

        date, err := time.Parse(
            "2006-01-02",
            filters.StartDate,
        )

        if err != nil || date.IsZero() {

            return criteria, fmt.Errorf(
                "Invalid start date",
            )
        }

        criteria.SentSince = date
    }

    if filters.EndDate != "" {

        date, err := time.Parse(
            "2006-01-02",
            filters.EndDate,
        )

        if err != nil || date.IsZero() {

            return criteria, fmt.Errorf(
                "Invalid end date",
            )
        }

        criteria.SentBefore = date.AddDate(
            0, 0, 1,
        )
    }

    if !criteria.SentSince.IsZero() &&
        !criteria.SentBefore.IsZero() &&
        !criteria.SentSince.Before(
            criteria.SentBefore,
        ) {

        return criteria, fmt.Errorf(
            "Invalid date range",
        )
    }

    switch filters.ReadStatus {

    case "read":

        criteria.Flag = append(
            criteria.Flag,
            imap.FlagSeen,
        )

    case "unread":

        criteria.NotFlag = append(
            criteria.NotFlag,
            imap.FlagSeen,
        )
    }

    if filters.Starred {

        criteria.Flag = append(
            criteria.Flag,
            imap.FlagFlagged,
        )
    }

    if filters.Answered {

        criteria.Flag = append(
            criteria.Flag,
            imap.FlagAnswered,
        )
    }

    return criteria, nil
}

func (filters SearchFilters) Values() url.Values {

    values := url.Values{}

    fields := map[string]string{
        "q":           filters.Query,
        "from":        filters.From,
        "to":          filters.To,
        "subject":     filters.Subject,
        "body":        filters.Body,
        "start_date":  filters.StartDate,
        "end_date":    filters.EndDate,
        "read_status": filters.ReadStatus,
    }

    for key, value := range fields {

        if value != "" {
            values.Set(key, value)
        }
    }

    if filters.Starred {
        values.Set("starred", "true")
    }

    if filters.Answered {
        values.Set("answered", "true")
    }

    return values
}

func (filters SearchFilters) Active() bool {

    return len(filters.Values()) > 0
}

func InboxSearchURL(
    mailbox string,
    page int,
    searchQuery string,
) string {

    values := url.Values{}

    parsed, err := url.ParseQuery(searchQuery)

    if err == nil {

        filters, err := ParseSearchFilters(parsed)

        if err == nil {

            if _, err := filters.Criteria(); err == nil {
                values = filters.Values()
            }
        }
    }

    values.Set("mailbox", mailbox)
    values.Set("page", strconv.Itoa(page))

    return "/inbox?" + values.Encode()
}







