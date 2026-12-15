package main

import (
    "crypto/rand"
    "crypto/sha256"
    "crypto/subtle"
    "encoding/hex"
    "html/template"
    "net/http"
    "sync"
    "time"
)

const SessionDuration = 24 * time.Hour
const SessionCookie = "emailclient_session"

type Auth struct {
    username string
    password string
    origin string
    secureCookie bool

    sessions map[string]time.Time
    mutex    sync.Mutex
}

func NewAuth(username string, 
             password string,
             origin string,
             secureCookie bool,
) *Auth {

    return &Auth{
        username: username,
        password: password,
        origin: origin,
        secureCookie: secureCookie,
        sessions: make(map[string]time.Time),
    }
}

func (a *Auth) CreateSession() (string, error) {

    var randomBytes [32]byte

    if _, err := rand.Read(randomBytes[:]); err != nil {
        return "", err
    }

    token := hex.EncodeToString(randomBytes[:])

    a.mutex.Lock()
    defer a.mutex.Unlock()

    now := time.Now()

    for key, expiration := range a.sessions {
        if !now.Before(expiration) {
            delete(a.sessions, key)
        }
    }

    a.sessions[token] = now.Add(SessionDuration)

    return token, nil
}

func (a *Auth) ValidateSession(token string) bool {

    a.mutex.Lock()
    defer a.mutex.Unlock()

    expiration, exists := a.sessions[token]

    if !exists {
        return false
    }

    if !time.Now().Before(expiration) {

        delete(a.sessions, token)

        return false
    }

    return true
}

func (a *Auth) DeleteSession(token string) {

    a.mutex.Lock()
    defer a.mutex.Unlock()

    delete(a.sessions, token)
}

func SecureCompare(a, b string) bool {

    hashA := sha256.Sum256([]byte(a))
    hashB := sha256.Sum256([]byte(b))

    return subtle.ConstantTimeCompare(
        hashA[:],
        hashB[:],
    ) == 1
}

func (a *Auth) LoginHandler(
    tmpl *template.Template,
) http.HandlerFunc {

    return func(w http.ResponseWriter, r *http.Request) {

        w.Header().Set("Cache-Control", "no-store")

        switch r.Method {

        case http.MethodGet:

            tmpl.ExecuteTemplate(w, "login.html", nil)

        case http.MethodPost:

            if r.Header.Get("Origin") != a.origin {
                http.Error(w, "Invalid origin", http.StatusForbidden)
                return
            }

            r.Body = http.MaxBytesReader(w, r.Body, 4096) // we still pass w becuase it lets the http server to send the client an appropriate response when something unintended happen

            if err := r.ParseForm(); err != nil {
                http.Error(w, "Invalid form", http.StatusBadRequest)
                return
            }

            username := r.PostForm.Get("username")
            password := r.PostForm.Get("password")

            validUser := SecureCompare(username, a.username)
            validPassword := SecureCompare(password, a.password)

            if !validUser || !validPassword {

                w.WriteHeader(http.StatusUnauthorized)

                tmpl.ExecuteTemplate(w, "login.html", struct {
                    Error string
                }{
                    Error: "Invalid username or password",
                })

                return
            }

            token, err := a.CreateSession()

            if err != nil {
                http.Error(
                    w,
                    "Session creation failed",
                    http.StatusInternalServerError,
                )
                return
            }

            http.SetCookie(w, &http.Cookie{
                Name:     SessionCookie,
                Value:    token,
                Path:     "/",
                HttpOnly: true,
                Secure:   a.secureCookie, 
                SameSite: http.SameSiteStrictMode,
                MaxAge:   int(SessionDuration.Seconds()),
            })

            http.Redirect(
                w,
                r,
                "/inbox",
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

func (a *Auth) RequireAuth(
    next http.HandlerFunc,
) http.HandlerFunc {

    return func(w http.ResponseWriter, r *http.Request) {

        w.Header().Set("Cache-Control", "no-store")

        cookie, err := r.Cookie(SessionCookie)

        if err != nil || !a.ValidateSession(cookie.Value) {

            http.Redirect(
                w,
                r,
                "/login",
                http.StatusSeeOther,
            )

            return
        }

        next(w, r)
    }
}

func (a *Auth) LogoutHandler(
    w http.ResponseWriter,
    r *http.Request,
) {

    if r.Method != http.MethodPost {
        w.Header().Set("Allow", "POST")
        http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
        return
    }

    if r.Header.Get("Origin") != a.origin {
        http.Error(w, "Invalid origin", http.StatusForbidden)
        return
    }

    w.Header().Set("Cache-Control", "no-store")

    cookie, err := r.Cookie(SessionCookie)

    if err == nil {
        a.DeleteSession(cookie.Value)
    }

    // Instruct the browser to delete the cookie.
    http.SetCookie(w, &http.Cookie{
        Name:     SessionCookie,
        Value:    "",
        Path:     "/",
        HttpOnly: true,
        Secure:   a.secureCookie,
        SameSite: http.SameSiteStrictMode,
        MaxAge:   -1,
    })

    http.Redirect(
        w,
        r,
        "/login",
        http.StatusSeeOther,
    )
}


