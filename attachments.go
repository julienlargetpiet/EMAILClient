package main

import (
    "mime"
    "net/http"
    "path"
    "strconv"
    "strings"
    "unicode"
)

func SafeAttachmentFilename(filename string) string {

    // Normalize Windows-style path separators.
    filename = strings.ReplaceAll(filename, "\\", "/")

    // Remove any directory components.
    filename = path.Base(filename)

    // Remove control characters.
    filename = strings.Map(func(r rune) rune {

        if unicode.IsControl(r) {
            return -1
        }

        return r

    }, filename)

    filename = strings.TrimSpace(filename)

    // Provide a fallback filename when necessary.
    switch filename {

    case "", ".", "..", "/":
        return "attachment.bin"

    default:
        return filename
    }
}

func DownloadAttachment(
    w http.ResponseWriter,
    attachment Attachment,
) error {

    filename := SafeAttachmentFilename(
        attachment.Filename,
    )

    disposition := mime.FormatMediaType(
        "attachment",
        map[string]string{
            "filename": filename,
        },
    )

    if disposition == "" {
        disposition = "attachment"
    }

    // Treat the attachment as generic binary data.
    w.Header().Set(
        "Content-Type",
        "application/octet-stream",
    )

    // Instruct the browser to download the file.
    w.Header().Set(
        "Content-Disposition",
        disposition,
    )

    // Prevent MIME type sniffing.
    w.Header().Set(
        "X-Content-Type-Options",
        "nosniff",
    )

    // Prevent caching of private attachments.
    w.Header().Set(
        "Cache-Control",
        "no-store",
    )

    // Additional protection against inline rendering.
    w.Header().Set(
        "Content-Security-Policy",
        "default-src 'none'; sandbox",
    )

    // Specify the exact binary payload size.
    w.Header().Set(
        "Content-Length",
        strconv.Itoa(len(attachment.Data)),
    )

    // Send the original decoded binary content.
    _, err := w.Write(attachment.Data)

    return err
}

func PreviewImage(
    w http.ResponseWriter,
    attachment Attachment,
) error {

    if !attachment.CanPreviewImage() {

        http.Error(
            w,
            "Unsupported image preview",
            http.StatusUnsupportedMediaType,
        )

        return nil
    }

    data := ImageToPNG(attachment.Data)

    if len(data) == 0 {

        http.Error(
            w,
            "Image validation failed",
            http.StatusUnprocessableEntity,
        )

        return nil
    }

    w.Header().Set(
        "Content-Type",
        "image/png",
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

    w.Header().Set(
        "Content-Length",
        strconv.Itoa(len(data)),
    )

    _, err := w.Write(data)

    return err
}


