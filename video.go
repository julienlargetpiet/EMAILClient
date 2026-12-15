package main

import (
    "bytes"
    "net/http"
    "time"
)

const MaxVideoPreviewSize = 15 * 1024 * 1024

func DetectVideoType(data []byte) string {

    if len(data) < 12 ||
        len(data) > MaxVideoPreviewSize {

        return ""
    }

    // Identify the format from the binary content.
    switch http.DetectContentType(data) {

    case "video/mp4":
        return "video/mp4"

    case "video/webm":
        return "video/webm"

    default:
        return ""
    }
}

func PreviewVideo(
    w http.ResponseWriter,
    r *http.Request,
    attachment Attachment,
) {

    if !attachment.CanPreviewVideo() {

        http.Error(
            w,
            "Unsupported video preview",
            http.StatusUnsupportedMediaType,
        )

        return
    }

    contentType := DetectVideoType(attachment.Data)

    w.Header().Set(
        "Content-Type",
        contentType,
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

    // Serve the video with HTTP Range support.
    http.ServeContent(
        w,
        r,
        SafeAttachmentFilename(attachment.Filename),
        time.Time{},
        bytes.NewReader(attachment.Data),
    )
}



