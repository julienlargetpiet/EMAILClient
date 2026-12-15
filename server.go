package main

import (
    "html/template"
    "log"
    "net/http"
    "math"
    "strconv"
    "net/url"
    "errors"
    "fmt"
    "time"
    "strings"

    "github.com/emersion/go-imap/v2"
    "github.com/emersion/go-imap/v2/imapclient"
)

type MessageMode int

const (
    MessageFull MessageMode = iota
    MessageHTML
    MessageAttachment
    MessagePreview
)

const MessagesPerPage = 10

type MessageView struct {
    Mailbox     string
    UIDValidity uint32
    Page        int

    Message *imapclient.FetchMessageBuffer
    Email   *ParsedEmail

    SearchQuery string
    BackURL     string

    MoveDestinations []string
    TrashMailbox     string
    IsTrash          bool
}

type InboxPage struct {
    *MessagePage

    Mailbox string
    Mailboxes []string

    CurrentPage int
    TotalPages  int
    PageNumbers []int

    PreviousPage int
    NextPage     int

    HasPrevious bool
    HasNext     bool

    Search      SearchFilters
    SearchQuery string

    MoveDestinations []string
    TrashMailbox     string
    IsTrash          bool

    UnreadCounts map[string]uint32

}

func (page InboxPage) Pagination() []int {

    var pages []int

    previous := 0

    for number := 1; number <= page.TotalPages; number++ {

        visible :=
            page.TotalPages <= 5 ||
            number == 1 ||
            number == page.TotalPages ||
            (number >= page.CurrentPage - 1 &&
                number <= page.CurrentPage + 1)

        if !visible {
            continue
        }

        if previous != 0 && number-previous > 1 {

            pages = append(pages, 0)
        }

        pages = append(pages, number)

        previous = number
    }

    return pages
}


func (page InboxPage) PageURL(
    number int,
) string {

    return InboxSearchURL(
        page.Mailbox,
        number,
        page.SearchQuery,
    )
}

func InboxHandler(
    pool *IMAPPool,
    tmpl *template.Template,
) http.HandlerFunc {

    return func(w http.ResponseWriter, r *http.Request) {

        defer LogDuration("InboxHandler", time.Now())

        if r.Method != http.MethodGet {
            w.Header().Set("Allow", http.MethodGet)
            http.Error(
                w,
                "Method not allowed",
                http.StatusMethodNotAllowed,
            )
            return
        }

        pageNumber := 1

        if value := r.URL.Query().Get("page"); value != "" {

            number, err := strconv.Atoi(value)

            if err != nil ||
                number < 1 ||
                number-1 > math.MaxInt/MessagesPerPage {

                http.Error(
                    w,
                    "Invalid page number",
                    http.StatusBadRequest,
                )
                return
            }

            pageNumber = number
        }

        offset := (pageNumber - 1) * MessagesPerPage

        mailbox := r.URL.Query().Get("mailbox")

        if mailbox == "" || strings.EqualFold(mailbox, "INBOX") {
            mailbox = "INBOX"
        }

        client, err := pool.Acquire(r.Context())

        if err != nil {
            log.Println(err)
            http.Error(
                w,
                "IMAP connection failed",
                http.StatusBadGateway,
            )
            return
        }

        reusable := true
        
        defer func() {
        
            pool.Release(client, reusable)
        
        }()

        // Retrieve mailbox information only once.
        mailboxes, err := ListMailboxesWithStatus(client)

        if err != nil {

            reusable = false

            log.Println(err)

            http.Error(
                w,
                "Mailbox listing failed",
                http.StatusBadGateway,
            )

            return
        }

        var mailboxNames []string
        var destinations []string
        var trashDestinations []string

        unreadCounts := make(map[string]uint32)

        mailboxFound := false
        isTrash := false

        // Extract all required mailbox information locally.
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

            mailboxNames = append(
                mailboxNames,
                item.Mailbox,
            )

            // Extract the unread count when available.
            if item.Status != nil &&
                item.Status.NumUnseen != nil {

                unreadCounts[item.Mailbox] =
                    *item.Status.NumUnseen
            }

            // Identify the current mailbox.
            if item.Mailbox == mailbox ||
                (mailbox == "INBOX" &&
                    strings.EqualFold(item.Mailbox, "INBOX")) {

                mailboxFound = true
                isTrash = isTrashMailbox

            } else {

                // All other selectable mailboxes are
                // potential move destinations.
                destinations = append(
                    destinations,
                    item.Mailbox,
                )

                if isTrashMailbox {

                    trashDestinations = append(
                        trashDestinations,
                        item.Mailbox,
                    )
                }
            }
        }

        // Only use Trash when the destination is unambiguous.
        trashMailbox := ""

        if len(trashDestinations) == 1 {

            trashMailbox = trashDestinations[0]
        }

        if !mailboxFound {

            if mailbox != "INBOX" {

                http.Redirect(
                    w,
                    r,
                    "/inbox",
                    http.StatusSeeOther,
                )

                return
            }

            http.Error(
                w,
                "INBOX unavailable",
                http.StatusNotFound,
            )

            return
        }

        filters, err := ParseSearchFilters(
            r.URL.Query(),
        )

        if err != nil {

            http.Error(
                w,
                err.Error(),
                http.StatusBadRequest,
            )

            return
        }

        criteria, err := filters.Criteria()

        if err != nil {

            http.Error(
                w,
                err.Error(),
                http.StatusBadRequest,
            )

            return
        }

        searchQuery := filters.Values().Encode()

        var page *MessagePage
        
        if filters.Active() {
        
            page, err = SearchMessages(
                client,
                mailbox,
                criteria,
                offset,
                MessagesPerPage,
            )
        
        } else {
        
            page, err = FetchMailboxPage(
                client,
                mailbox,
                offset,
                MessagesPerPage,
            )
        }

        if err != nil {

            reusable = false

            log.Println(err)

            http.Error(
                w,
                "Message retrieval failed",
                http.StatusBadGateway,
            )

            return
        }

        totalPages := page.Total / MessagesPerPage

        if page.Total%MessagesPerPage != 0 {
            totalPages++
        }

        if totalPages == 0 {
            totalPages = 1
        }

        // Redirect to the last available page if the requested page
        // no longer exists, for example after deleting messages.
        if pageNumber > totalPages {

            http.Redirect(
                w,
                r,
                InboxSearchURL(
                    mailbox,
                    totalPages,
                    searchQuery,
                ),
                http.StatusSeeOther,
            )

            return
        }

        pageNumbers := make([]int, totalPages)

        for i := range pageNumbers {

            pageNumbers[i] = i + 1
        }

        // Prepare the data for the HTML template.
        view := InboxPage{
            MessagePage: page,

            Mailbox:   mailbox,
            Mailboxes: mailboxNames,

            CurrentPage: pageNumber,
            TotalPages:  totalPages,
            PageNumbers: pageNumbers,

            PreviousPage: pageNumber - 1,
            NextPage:     pageNumber + 1,

            HasPrevious: pageNumber > 1,
            HasNext:     pageNumber < totalPages,

            Search:      filters,
            SearchQuery: searchQuery,

            MoveDestinations: destinations,
            TrashMailbox:     trashMailbox,
            IsTrash:          isTrash,

            UnreadCounts: unreadCounts,
        }

        w.Header().Set(
            "Content-Type",
            "text/html; charset=utf-8",
        )

        if err := tmpl.ExecuteTemplate(
            w,
            "inbox.html",
            view,
        ); err != nil {

            log.Println("Template rendering failed:", err)
        }
    }
}

func MessageHandler(
    pool *IMAPPool,
    tmpl *template.Template,
    mode MessageMode,
) http.HandlerFunc {

    return func(w http.ResponseWriter, r *http.Request) {

        defer LogDuration("MessageHandler", time.Now())

        if r.Method != http.MethodGet {
            w.Header().Set("Allow", "GET")
            http.Error(
                w,
                "Method not allowed",
                http.StatusMethodNotAllowed,
            )
            return
        }

        query := r.URL.Query()

        mailbox := query.Get("mailbox")

        if mailbox == "" {
            http.Error(w, "Missing mailbox", http.StatusBadRequest)
            return
        }

        uid, err := strconv.ParseUint(query.Get("uid"), 10, 32)

        if err != nil || uid == 0 {
            http.Error(w, "Invalid UID", http.StatusBadRequest)
            return
        }

        uidValidity, err := strconv.ParseUint(
            query.Get("uidvalidity"),
            10,
            32,
        )

        if err != nil || uidValidity == 0 {
            http.Error(w, "Invalid UIDValidity", http.StatusBadRequest)
            return
        }

        pageNumber := 1

        if value := query.Get("page"); value != "" {

            number, err := strconv.Atoi(value)

            if err == nil && number > 0 &&
                number - 1 <= math.MaxInt / MessagesPerPage {

                pageNumber = number
            }
        }

        client, err := pool.Acquire(r.Context())

        if err != nil {
            log.Println(err)
            http.Error(w, "IMAP connection failed", http.StatusBadGateway)
            return
        }

        reusable := true
        
        defer func() {
        
            pool.Release(client, reusable)
        
        }()

        message, raw, err := FetchMessage(
            client,
            mailbox,
            imap.UID(uid),
            uint32(uidValidity),
        )

        if err != nil {

            reusable = false

            if (mode == MessageHTML || mode == MessagePreview) &&
                (errors.Is(err, ErrUIDValidityChanged) ||
                    errors.Is(err, ErrMessageNotFound) ||
                    errors.Is(err, ErrMailboxNotFound)) {
            
                http.Error(
                    w,
                    "Message no longer available. Refresh the mailbox.",
                    http.StatusConflict,
                )
            
                return
            }

            switch {

            case errors.Is(err, ErrUIDValidityChanged),
                errors.Is(err, ErrMessageNotFound):

                // Refresh the mailbox instead of using stale UIDs.
                params := url.Values{}

                params.Set("mailbox", mailbox)
                params.Set("page", "1")

                http.Redirect(
                    w,
                    r,
                    "/inbox?"+params.Encode(),
                    http.StatusSeeOther,
                )

            case errors.Is(err, ErrMailboxNotFound):

                // Refresh the mailbox list through the inbox handler.
                http.Redirect(w, r, "/inbox", http.StatusSeeOther)

            case errors.Is(err, ErrMessageTooLarge):

                http.Error(
                    w,
                    "Message exceeds the supported size",
                    http.StatusUnprocessableEntity,
                )

            default:

                log.Println(err)

                http.Error(
                    w,
                    "Message retrieval failed",
                    http.StatusBadGateway,
                )
            }

            return
        }

        email, err := ParseEmail(raw)

        if err != nil {
            log.Println(err)
            http.Error(w, "MIME parsing failed", http.StatusBadGateway)
            return
        }

        if mode == MessageAttachment ||
            mode == MessagePreview {
        
            index, err := strconv.Atoi(
                query.Get("index"),
            )
        
            if err != nil ||
                index < 0 ||
                index >= len(email.Attachments) {
        
                http.Error(
                    w,
                    "Invalid attachment index",
                    http.StatusBadRequest,
                )
        
                return
            }
        
            attachment := email.Attachments[index]
        
            switch mode {
            
            case MessageAttachment:
            
                err = DownloadAttachment(w, attachment)
            
            case MessagePreview:
            
                switch {
            
                case attachment.CanPreviewImage():
            
                    err = PreviewImage(w, attachment)
            
                case attachment.CanPreviewAudio():
            
                    PreviewAudio(w, r, attachment)

                case attachment.CanPreviewVideo():

                    PreviewVideo(w, r, attachment)
           
                case attachment.CanPreviewText():

                    err = PreviewText(w, attachment)

                case attachment.CanPreviewPDF():

                    PreviewPDF(w, r, attachment)

                default:
            
                    http.Error(
                        w,
                        "Unsupported attachment preview",
                        http.StatusUnsupportedMediaType,
                    )
            
                    return
                }
            }

            if err != nil {
                log.Println("Attachment response failed:", err)
            }
        
            return
        }



        if mode == MessageHTML {
        
            allowRemote := r.URL.Query().Get("remote") == "1"
        
            // Only enable remote mode from an iframe requested
            // by our own web application.
            if allowRemote &&
                (r.Header.Get("Sec-Fetch-Site") != "same-origin" ||
                    r.Header.Get("Sec-Fetch-Dest") != "iframe") {
        
                http.Error(
                    w,
                    "Invalid remote image request",
                    http.StatusForbidden,
                )
        
                return
            }
        
            if err := RenderEmailHTML(
                w,
                email,
                allowRemote,
            ); err != nil {
        
                log.Println("HTML rendering failed:", err)
            }
        
            return
        }

        var destinations []string
        var trashMailbox string
        var isTrash bool
        
        mailboxes, err := ListMailboxes(client)
        
        if err != nil {
       
            reusable = false

            log.Println("Mailbox listing failed:", err)
        
        } else {
        
            destinations, trashMailbox, isTrash =
                GetMailboxActions(mailboxes, mailbox)
        }

        view := MessageView{
            Mailbox:     mailbox,
            UIDValidity: uint32(uidValidity),
            Page:        pageNumber,
            Message:     message,
            Email:       email,
            MoveDestinations: destinations,
            TrashMailbox: trashMailbox,
            IsTrash:      isTrash,
            
            SearchQuery: r.URL.Query().Get("search"),
            
            BackURL: InboxSearchURL(
                mailbox,
                pageNumber,
                r.URL.Query().Get("search"),
            ),

        }

        w.Header().Set(
            "Content-Type",
            "text/html; charset=utf-8",
        )

        if err := tmpl.ExecuteTemplate(
            w,
            "message.html",
            view,
        ); err != nil {
            log.Println("Template rendering failed:", err)
        }
    }
}

func MessageFlagHandler(
    pool *IMAPPool,
    origin string,
    flag imap.Flag,
) http.HandlerFunc {

    return func(
        w http.ResponseWriter,
        r *http.Request,
    ) {

        if r.Method != http.MethodPost {

            w.Header().Set("Allow", "POST")

            http.Error(
                w,
                "Method not allowed",
                http.StatusMethodNotAllowed,
            )

            return
        }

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

        mailbox := r.PostForm.Get("mailbox")

        uid, uidErr := strconv.ParseUint(
            r.PostForm.Get("uid"),
            10,
            32,
        )

        uidValidity, validityErr := strconv.ParseUint(
            r.PostForm.Get("uidvalidity"),
            10,
            32,
        )

        page, pageErr := strconv.Atoi(
            r.PostForm.Get("page"),
        )

        enabled := r.PostForm.Get("enabled")

        if mailbox == "" ||
            uidErr != nil ||
            uid == 0 ||
            validityErr != nil ||
            uidValidity == 0 ||
            pageErr != nil ||
            page < 1 ||
            (enabled != "true" && enabled != "false") {

            http.Error(
                w,
                "Invalid message parameters",
                http.StatusBadRequest,
            )

            return
        }

        client, err := pool.Acquire(r.Context())

        if err != nil {

            log.Println("IMAP connection failed:", err)

            http.Error(
                w,
                "IMAP connection failed",
                http.StatusBadGateway,
            )

            return
        }

        reusable := true

        defer func () {
            pool.Release(client, reusable)
        }()

        err = SetMessageFlag(
            client,
            mailbox,
            imap.UID(uid),
            uint32(uidValidity),
            flag,
            enabled == "true",
        )

        if errors.Is(err, ErrUIDValidityChanged) {

            params := url.Values{}

            params.Set("mailbox", mailbox)
            params.Set("page", "1")

            http.Redirect(
                w,
                r,
                "/inbox?"+params.Encode(),
                http.StatusSeeOther,
            )

            return
        }

        if errors.Is(err, ErrMailboxNotFound) {

            http.Redirect(
                w,
                r,
                "/inbox",
                http.StatusSeeOther,
            )

            return
        }

        if err != nil {

            reusable = false

            log.Println("Message flag update failed:", err)

            http.Error(
                w,
                "Message flag update failed",
                http.StatusBadGateway,
            )

            return
        }

        // Return to the same message.
        params := url.Values{}

        params.Set("mailbox", mailbox)
        params.Set("uid", strconv.FormatUint(uid, 10))
        params.Set(
            "uidvalidity",
            strconv.FormatUint(uidValidity, 10),
        )
        params.Set("page", strconv.Itoa(page))
        params.Set("search", r.PostForm.Get("search"))

        http.Redirect(
            w,
            r,
            "/message?"+params.Encode(),
            http.StatusSeeOther,
        )
    }
}

func MessageMoveHandler(
    pool *IMAPPool,
    origin string,
) http.HandlerFunc {

    return func(
        w http.ResponseWriter,
        r *http.Request,
    ) {

        if r.Method != http.MethodPost {

            w.Header().Set("Allow", "POST")

            http.Error(
                w,
                "Method not allowed",
                http.StatusMethodNotAllowed,
            )

            return
        }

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

        source := r.PostForm.Get("mailbox")

        destination := r.PostForm.Get("destination")

        uid, uidErr := strconv.ParseUint(
            r.PostForm.Get("uid"),
            10,
            32,
        )

        uidValidity, validityErr := strconv.ParseUint(
            r.PostForm.Get("uidvalidity"),
            10,
            32,
        )

        page, pageErr := strconv.Atoi(
            r.PostForm.Get("page"),
        )

        if source == "" ||
            destination == "" ||
            source == destination ||
            uidErr != nil ||
            uid == 0 ||
            validityErr != nil ||
            uidValidity == 0 ||
            pageErr != nil ||
            page < 1 {

            http.Error(
                w,
                "Invalid move parameters",
                http.StatusBadRequest,
            )

            return
        }

        client, err := pool.Acquire(r.Context())

        if err != nil {

            log.Println("IMAP connection failed:", err)

            http.Error(
                w,
                "IMAP connection failed",
                http.StatusBadGateway,
            )

            return
        }

        reusable := true

        defer func () {
            pool.Release(client, reusable)
        }()

        // Validate the destination against the current
        // mailbox list, rather than trusting the form.
        destinations, err := ListMoveDestinations(
            client,
            source,
        )

        if err != nil {

            reusable = false

            log.Println("Mailbox listing failed:", err)

            http.Error(
                w,
                "Mailbox listing failed",
                http.StatusBadGateway,
            )

            return
        }

        validDestination := false

        for _, mailbox := range destinations {

            if mailbox == destination {

                validDestination = true
                break
            }
        }

        if !validDestination {

            http.Error(
                w,
                "Invalid destination mailbox",
                http.StatusBadRequest,
            )

            return
        }

        _, err = MoveMessage(
            client,
            source,
            destination,
            imap.UID(uid),
            uint32(uidValidity),
        )

        if errors.Is(err, ErrUIDValidityChanged) {

            params := url.Values{}

            params.Set("mailbox", source)
            params.Set("page", "1")

            http.Redirect(
                w,
                r,
                "/inbox?"+params.Encode(),
                http.StatusSeeOther,
            )

            return
        }

        if errors.Is(err, ErrMailboxNotFound) {

            http.Redirect(
                w,
                r,
                "/inbox",
                http.StatusSeeOther,
            )

            return
        }

        if err != nil {

            reusable = false

            log.Println("Message move failed:", err)

            http.Error(
                w,
                "Message move failed",
                http.StatusBadGateway,
            )

            return
        }

        // Return to the original mailbox and page.
        http.Redirect(
            w,
            r,
            InboxSearchURL(
                source,
                page,
                r.PostForm.Get("search"),
            ),
            http.StatusSeeOther,
        )

    }
}

func MessageDeleteHandler(
    pool *IMAPPool,
    origin string,
) http.HandlerFunc {

    return func(
        w http.ResponseWriter,
        r *http.Request,
    ) {

        if r.Method != http.MethodPost {

            w.Header().Set("Allow", "POST")

            http.Error(
                w,
                "Method not allowed",
                http.StatusMethodNotAllowed,
            )

            return
        }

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

        mailbox := r.PostForm.Get("mailbox")

        uid, uidErr := strconv.ParseUint(
            r.PostForm.Get("uid"),
            10,
            32,
        )

        uidValidity, validityErr := strconv.ParseUint(
            r.PostForm.Get("uidvalidity"),
            10,
            32,
        )

        page, pageErr := strconv.Atoi(
            r.PostForm.Get("page"),
        )

        confirmed := r.PostForm.Get("confirmed")

        if mailbox == "" ||
            uidErr != nil ||
            uid == 0 ||
            validityErr != nil ||
            uidValidity == 0 ||
            pageErr != nil ||
            page < 1 ||
            confirmed != "true" {

            http.Error(
                w,
                "Invalid deletion parameters",
                http.StatusBadRequest,
            )

            return
        }

        client, err := pool.Acquire(r.Context())

        if err != nil {

            log.Println("IMAP connection failed:", err)

            http.Error(
                w,
                "IMAP connection failed",
                http.StatusBadGateway,
            )

            return
        }

        reusable := true

        defer func() {
            pool.Release(client, reusable)
        }()

        // Permanent deletion is only allowed in Trash.
        isTrash, err := IsTrashMailbox(
            client,
            mailbox,
        )

        if err != nil {

            reusable = false

            log.Println("Trash verification failed:", err)

            http.Error(
                w,
                "Trash verification failed",
                http.StatusBadGateway,
            )

            return
        }

        if !isTrash {

            http.Error(
                w,
                "Permanent deletion is only allowed in Trash",
                http.StatusForbidden,
            )

            return
        }

        // Permanently delete the message.
        err = DeleteMessage(
            client,
            mailbox,
            imap.UID(uid),
            uint32(uidValidity),
        )

        if errors.Is(err, ErrUIDValidityChanged) {

            params := url.Values{}

            params.Set("mailbox", mailbox)
            params.Set("page", "1")

            http.Redirect(
                w,
                r,
                "/inbox?"+params.Encode(),
                http.StatusSeeOther,
            )

            return
        }

        if errors.Is(err, ErrMailboxNotFound) {

            http.Redirect(
                w,
                r,
                "/inbox",
                http.StatusSeeOther,
            )

            return
        }

        if err != nil {

            reusable = false

            log.Println("Message deletion failed:", err)

            http.Error(
                w,
                "Message deletion failed",
                http.StatusBadGateway,
            )

            return
        }

        http.Redirect(
            w,
            r,
            InboxSearchURL(
                mailbox,
                page,
                r.PostForm.Get("search"),
            ),
            http.StatusSeeOther,
        )

    }
}

func ParseBulkUIDs(values []string) ([]imap.UID, error) {

    if len(values) == 0 ||
        len(values) > MessagesPerPage {

        return nil, fmt.Errorf("Invalid message count")
    }

    uids := make([]imap.UID, 0, len(values))

    for _, value := range values {

        uid, err := strconv.ParseUint(value, 10, 32)

        if err != nil || uid == 0 {
            return nil, fmt.Errorf("Invalid UID")
        }

        uids = append(uids, imap.UID(uid))
    }

    return uids, nil
}

func MessageBulkHandler(
    pool *IMAPPool,
    origin string,
) http.HandlerFunc {

    return func(
        w http.ResponseWriter,
        r *http.Request,
    ) {

        if r.Method != http.MethodPost {

            w.Header().Set("Allow", "POST")

            http.Error(
                w,
                "Method not allowed",
                http.StatusMethodNotAllowed,
            )

            return
        }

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
            8192,
        )

        if err := r.ParseForm(); err != nil {

            http.Error(
                w,
                "Invalid form",
                http.StatusBadRequest,
            )

            return
        }

        mailbox := r.PostForm.Get("mailbox")
        action := r.PostForm.Get("action")
        destination := r.PostForm.Get("destination")

        uidValidity, validityErr := strconv.ParseUint(
            r.PostForm.Get("uidvalidity"),
            10,
            32,
        )

        page, pageErr := strconv.Atoi(
            r.PostForm.Get("page"),
        )

        uids, uidErr := ParseBulkUIDs(
            r.PostForm["uids"],
        )

        if mailbox == "" ||
            validityErr != nil ||
            uidValidity == 0 ||
            pageErr != nil ||
            page < 1 ||
            uidErr != nil {

            http.Error(
                w,
                "Invalid bulk operation parameters",
                http.StatusBadRequest,
            )

            return
        }

        switch action {

        case "read", "unread",
            "star", "unstar",
            "move", "trash", "delete":

        default:

            http.Error(
                w,
                "Invalid bulk action",
                http.StatusBadRequest,
            )

            return
        }

        client, err := pool.Acquire(r.Context())

        if err != nil {

            log.Println("IMAP connection failed:", err)

            http.Error(
                w,
                "IMAP connection failed",
                http.StatusBadGateway,
            )

            return
        }

        reusable := true

        defer func () {
            pool.Release(client, reusable)
        }()

        switch action {

        case "read", "unread":

            err = SetMessageFlags(
                client,
                mailbox,
                uids,
                uint32(uidValidity),
                imap.FlagSeen,
                action == "read",
            )

        case "star", "unstar":

            err = SetMessageFlags(
                client,
                mailbox,
                uids,
                uint32(uidValidity),
                imap.FlagFlagged,
                action == "star",
            )

        case "move", "trash":

            destinations, listErr := ListMoveDestinations(
                client,
                mailbox,
            )

            if listErr != nil {

                reusable = false

                log.Println(
                    "Mailbox listing failed:",
                    listErr,
                )

                http.Error(
                    w,
                    "Mailbox listing failed",
                    http.StatusBadGateway,
                )

                return
            }

            if action == "trash" {

                destination, err = FindTrashDestination(
                    client,
                    destinations,
                )

                if err != nil {

                    reusable = false

                    log.Println(
                        "Trash discovery failed:",
                        err,
                    )

                    http.Error(
                        w,
                        "Trash discovery failed",
                        http.StatusBadGateway,
                    )

                    return
                }
            }

            validDestination := false

            for _, name := range destinations {

                if name == destination {
                    validDestination = true
                    break
                }
            }

            if !validDestination {

                http.Error(
                    w,
                    "Invalid destination mailbox",
                    http.StatusBadRequest,
                )

                return
            }

            _, err = MoveMessages(
                client,
                mailbox,
                destination,
                uids,
                uint32(uidValidity),
            )

        case "delete":

            if r.PostForm.Get("confirmed") != "true" {

                http.Error(
                    w,
                    "Deletion confirmation required",
                    http.StatusBadRequest,
                )

                return
            }

            isTrash, trashErr := IsTrashMailbox(
                client,
                mailbox,
            )

            if trashErr != nil {

                reusable = false

                log.Println(
                    "Trash verification failed:",
                    trashErr,
                )

                http.Error(
                    w,
                    "Trash verification failed",
                    http.StatusBadGateway,
                )

                return
            }

            if !isTrash {

                http.Error(
                    w,
                    "Permanent deletion is only allowed in Trash",
                    http.StatusForbidden,
                )

                return
            }

            err = DeleteMessages(
                client,
                mailbox,
                uids,
                uint32(uidValidity),
            )
        }

        if errors.Is(err, ErrMailboxNotFound) {

            http.Redirect(
                w,
                r,
                "/inbox",
                http.StatusSeeOther,
            )

            return
        }

        if errors.Is(err, ErrUIDValidityChanged) {

            params := url.Values{}

            params.Set("mailbox", mailbox)
            params.Set("page", "1")

            http.Redirect(
                w,
                r,
                "/inbox?"+params.Encode(),
                http.StatusSeeOther,
            )

            return
        }

        if err != nil {

            reusable = false

            log.Println("Bulk operation failed:", err)

            http.Error(
                w,
                "Bulk operation failed",
                http.StatusBadGateway,
            )

            return
        }

        http.Redirect(
            w,
            r,
            InboxSearchURL(
                mailbox,
                page,
                r.PostForm.Get("search"),
            ),
            http.StatusSeeOther,
        )

    }
}




