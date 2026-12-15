package main

import (
    "bytes"
    "mime"
    "net/http"
    "time"
)

const MaxPDFPreviewSize = 15 * 1024 * 1024

func IsValidPreviewPDF(data []byte) bool {

    if len(data) < 8 ||
        len(data) > MaxPDFPreviewSize {

        return false
    }

    // Check the PDF binary signature.
    return bytes.HasPrefix(
        data,
        []byte("%PDF-"),
    )
}

func PreviewPDF(
    w http.ResponseWriter,
    r *http.Request,
    attachment Attachment,
) {

    if !attachment.CanPreviewPDF() {

        http.Error(
            w,
            "Unsupported PDF preview",
            http.StatusUnsupportedMediaType,
        )

        return
    }

    filename := SafeAttachmentFilename(
        attachment.Filename,
    )

    disposition := mime.FormatMediaType(
        "inline",
        map[string]string{
            "filename": filename,
        },
    )

    if disposition == "" {
        disposition = "inline"
    }

    w.Header().Set(
        "Content-Type",
        "application/pdf",
    )

    w.Header().Set(
        "Content-Disposition",
        disposition,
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
        "Referrer-Policy",
        "no-referrer",
    )

    w.Header().Set(
        "Content-Security-Policy",
        "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'",
    )

    http.ServeContent(
        w,
        r,
        filename,
        time.Time{},
        bytes.NewReader(attachment.Data),
    )
}


