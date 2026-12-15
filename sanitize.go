package main

import (
    "io"
    "net/http"
    "net/url"
    "regexp"
    "strings"

    "github.com/microcosm-cc/bluemonday"
)

var (
    emailHTMLPolicy  = CreateEmailHTMLPolicy(false)
    remoteHTMLPolicy = CreateEmailHTMLPolicy(true)
)

func CreateEmailHTMLPolicy(
    allowRemote bool,
) *bluemonday.Policy {

    policy := bluemonday.NewPolicy()

    // Basic document structure and formatting.
    policy.AllowElements(
        "div", "span", "p", "br", "hr",
        "h1", "h2", "h3", "h4", "h5", "h6",
        "b", "strong", "i", "em", "u", "s",
        "blockquote", "pre", "code",
        "ul", "ol", "li",
        "sub", "sup",
        "center", "small",
    )

    // Tables.
    policy.AllowElements(
        "table", "thead", "tbody", "tfoot",
        "tr", "td", "th", "caption",
    )

    policy.AllowAttrs("colspan", "rowspan").
        OnElements("td", "th")

    policy.AllowAttrs("style").Globally()

    policy.AllowStyles("color", "background-color").
        Matching(regexp.MustCompile(
            `(?i)^(#[0-9a-f]{3,8}|[a-z]+|rgba?\([0-9.,% ]+\))$`,
        )).
        Globally()

    policy.AllowStyles("font-weight").
        MatchingEnum(
            "normal", "bold",
            "100", "200", "300", "400", "500",
            "600", "700", "800", "900",
        ).
        Globally()

    policy.AllowStyles("font-style").
        MatchingEnum("normal", "italic", "oblique").
        Globally()

    policy.AllowStyles("font-family").
        Matching(regexp.MustCompile(
            `^[a-zA-Z0-9 ,'"_-]+$`,
        )).
        Globally()

    policy.AllowStyles("text-decoration").
        MatchingEnum("none", "underline", "line-through").
        Globally()

    policy.AllowStyles("text-align").
        MatchingEnum("left", "right", "center", "justify").
        Globally()

    policy.AllowStyles("vertical-align").
        MatchingEnum("top", "middle", "bottom", "baseline").
        Globally()

    policy.AllowStyles(
        "font-size", "line-height",
        "width", "max-width",
        "height", "max-height",
        "margin", "margin-top", "margin-bottom",
        "margin-left", "margin-right",
        "padding", "padding-top", "padding-bottom",
        "padding-left", "padding-right",
    ).
        Matching(regexp.MustCompile(
            `(?i)^(auto|[0-9]+(\.[0-9]+)?(px|pt|em|rem|%)?)( +[0-9]+(\.[0-9]+)?(px|pt|em|rem|%)?){0,3}$`,
        )).
        Globally()

    policy.AllowStyles(
        "border", "border-top", "border-bottom",
        "border-left", "border-right",
        "border-width", "border-color",
        "border-style", "border-radius",
        "border-collapse", "border-spacing",
    ).Globally()

    policy.AllowElements("a")
    policy.AllowAttrs("title").OnElements("a")
    
    policy.AllowAttrs("href").
        Matching(regexp.MustCompile(`(?i)^https?://`)).
        OnElements("a")

    policy.RequireParseableURLs(true)
    policy.AllowRelativeURLs(false)

    validURL := func(u *url.URL) bool {
        return u.Hostname() != "" && u.User == nil
    }

    policy.AllowURLSchemeWithCustomPolicy("http", validURL)
    policy.AllowURLSchemeWithCustomPolicy("https", validURL)

    policy.AddTargetBlankToFullyQualifiedLinks(true)
    policy.RequireNoReferrerOnLinks(true)

    // Allow images.
    policy.AllowElements("img")
    
    policy.AllowAttrs("alt", "title").
        OnElements("img")
    
    if allowRemote {
    
        // Allow validated embedded PNGs and HTTPS image URLs.
        policy.AllowAttrs("src").
            Matching(regexp.MustCompile(
                `^(data:image/png;base64,[A-Za-z0-9+/]+={0,2}|https://[^\s]+)$`,
            )).
            OnElements("img")
    
    } else {
    
        // Only allow validated embedded PNGs.
        policy.AllowAttrs("src").
            Matching(regexp.MustCompile(
                `^data:image/png;base64,[A-Za-z0-9+/]+={0,2}$`,
            )).
            OnElements("img")
    }
    
    // Allow the restricted data URL scheme.
    policy.AllowURLSchemeWithCustomPolicy(
        "data",
        func(u *url.URL) bool {
            return strings.HasPrefix(
                u.Opaque,
                "image/png;base64,",
            )
        },
    )

    return policy
}

//func SanitizeHTML(raw string) string {
//    return emailHTMLPolicy.Sanitize(raw)
//}

func RenderEmailHTML(
    w http.ResponseWriter,
    email *ParsedEmail,
    allowRemote bool,
) error {


    resolvedHTML, err := ResolveInlineImages(
        email.HTML,
        email.InlineImages,
        allowRemote,
    )
    
    if err != nil {
        http.Error(
            w,
            "HTML processing failed",
            http.StatusBadGateway,
        )
        return err
    }
    
    // Select the appropriate sanitization policy.
    policy := emailHTMLPolicy
    
    if allowRemote {
        policy = remoteHTMLPolicy
    }
    
    safeHTML := policy.Sanitize(resolvedHTML)


    w.Header().Set(
        "Content-Type",
        "text/html; charset=utf-8",
    )

    w.Header().Set(
        "X-Content-Type-Options",
        "nosniff",
    )

    // Prevent disclosure of the current URL through referrers.
    w.Header().Set(
        "Referrer-Policy",
        "no-referrer",
    )

    imagePolicy := "img-src data:; "
    
    if allowRemote {
        imagePolicy = "img-src data: https:; "
    }

    w.Header().Set(
        "Content-Security-Policy",
        "default-src 'none'; " +
            "script-src 'none'; " +
            "style-src 'none'; " +
            "style-src-attr 'unsafe-inline'; " +
            imagePolicy +
            "font-src 'none'; " +
            "connect-src 'none'; " +
            "object-src 'none'; " +
            "base-uri 'none'; " +
            "form-action 'none'; " +
            "frame-ancestors 'self'; " +
            "sandbox allow-popups allow-popups-to-escape-sandbox",
    )

    w.Header().Set("X-DNS-Prefetch-Control", "off")

    _, err = io.WriteString(
        w,
        "<!DOCTYPE html>"+
            "<html>"+
            "<head><meta charset=\"UTF-8\"></head>"+
            "<body>"+
            safeHTML+
            "</body>"+
            "</html>",
    )

    return err
}



