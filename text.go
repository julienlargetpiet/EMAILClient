package main

import (
    "net/http"
    "path/filepath"
    "strings"
    "unicode"
    "unicode/utf8"
)

const MaxTextPreviewSize = 256 * 1024

func IsSupportedTextType(
    mediaType string,
    filename string,
) bool {

    switch mediaType {

    case "text/plain",
        "text/markdown",
        "text/csv",
        "text/tab-separated-values",
        "text/html",
        "text/css",
        "text/javascript",
        "text/xml",
        "text/x-python",
        "text/x-go",
        "text/x-shellscript",
        "text/yaml",
        "application/json",
        "application/xml",
        "application/javascript",
        "application/yaml",
        "application/x-yaml",
        "application/toml",
        "application/sql":

        return true
    }

    // Some email clients classify source files as
    // generic binary attachments.
    if mediaType != "application/octet-stream" {
        return false
    }

    extension := strings.ToLower(
        filepath.Ext(filename),
    )

    switch extension {

    case ".txt", ".log",
        ".md", ".markdown",
        ".json", ".xml", ".yaml", ".yml", ".toml",
        ".csv", ".tsv",
        ".go", ".py", ".c", ".h", ".cpp",
        ".hpp", ".rs", ".java", ".js", ".ts",
        ".html", ".css",
        ".ini", ".conf", ".cfg",
        ".sh", ".bash", ".sql", ".r":

        return true

    default:
        return false
    }
}

func IsValidPreviewText(data []byte) bool {

    if len(data) == 0 ||
        len(data) > MaxTextPreviewSize {

        return false
    }

    if !utf8.Valid(data) {
        return false
    }

    // Reject control characters other than
    // ordinary text formatting characters.
    for _, character := range string(data) {

        if unicode.IsControl(character) &&
            character != '\n' &&
            character != '\r' &&
            character != '\t' {

            return false
        }
    }

    return true
}


func PreviewText(
    w http.ResponseWriter,
    attachment Attachment,
) error {

    if !attachment.CanPreviewText() {

        http.Error(
            w,
            "Unsupported text preview",
            http.StatusUnsupportedMediaType,
        )

        return nil
    }

    // Always return plain text, regardless
    // of the original MIME type.
    w.Header().Set(
        "Content-Type",
        "text/plain; charset=utf-8",
    )

    w.Header().Set(
        "Content-Disposition",
        "inline",
    )

    w.Header().Set(
        "X-Content-Type-Options",
        "nosniff",
    )

    w.Header().Set(
        "Cache-Control",
        "no-store",
    )

    w.Header().Set(
        "Cross-Origin-Resource-Policy",
        "same-origin",
    )

    w.Header().Set(
        "Content-Security-Policy",
        "default-src 'none'; sandbox",
    )

    _, err := w.Write(attachment.Data)

    return err
}



