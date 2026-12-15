package main

import (
    "bytes"
    "net/http"
    "time"
)

const MaxAudioPreviewSize = 15 * 1024 * 1024

func DetectAudioType(data []byte) string {

    if len(data) < 12 ||
        len(data) > MaxAudioPreviewSize {

        return ""
    }

    // FLAC signature.
    if bytes.HasPrefix(data, []byte("fLaC")) {
        return "audio/flac"
    }

    // MP3 frame synchronization and header checks.
    if data[0] == 0xFF &&
        data[1]&0xE0 == 0xE0 &&
        data[1]&0x18 != 0x08 &&
        data[1]&0x06 == 0x02 &&
        data[2]&0xF0 != 0xF0 &&
        data[2]&0x0C != 0x0C {

        return "audio/mpeg"
    }

    // Use Go's built-in MIME type detection.
    switch http.DetectContentType(data) {

    case "audio/mpeg":
        return "audio/mpeg"

    case "audio/wave", "audio/wav":
        return "audio/wav"

    case "application/ogg", "audio/ogg":
        return "audio/ogg"

    default:
        return ""
    }
}

func PreviewAudio(
    w http.ResponseWriter,
    r *http.Request,
    attachment Attachment,
) {

    if !attachment.CanPreviewAudio() {

        http.Error(
            w,
            "Unsupported audio preview",
            http.StatusUnsupportedMediaType,
        )

        return
    }

    contentType := DetectAudioType(attachment.Data)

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

    // Serve binary audio with HTTP Range support.
    http.ServeContent(
        w,
        r,
        SafeAttachmentFilename(attachment.Filename),
        time.Time{},
        bytes.NewReader(attachment.Data),
    )
}


