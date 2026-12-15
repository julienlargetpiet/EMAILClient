package main

import (
	"bytes"
	"fmt"
	"io"
    "mime"
    "strings"
    "time"

	"github.com/emersion/go-message/mail"
	_ "github.com/emersion/go-message/charset"
)

type Attachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

func (a Attachment) CanPreviewImage() bool {

    return IsSupportedImageType(a.ContentType) &&
        len(a.Data) > 0 &&
        len(a.Data) <= MaxInlineImageSize
}

func (a Attachment) CanPreviewPDF() bool {

    return a.ContentType == "application/pdf" &&
        IsValidPreviewPDF(a.Data)
}

func (a Attachment) CanPreviewText() bool {

    return IsSupportedTextType(
        a.ContentType,
        a.Filename,
    ) && IsValidPreviewText(a.Data)
}

func (a Attachment) CanPreviewVideo() bool {

    switch a.ContentType {

    case "video/mp4", "video/webm":

        return DetectVideoType(a.Data) == a.ContentType

    default:
        return false
    }
}

func (a Attachment) CanPreviewAudio() bool {

    switch a.ContentType {

    case "audio/mpeg",
        "audio/mp3",
        "audio/wav",
        "audio/wave",
        "audio/x-wav",
        "audio/vnd.wave",
        "audio/ogg",
        "application/ogg",
        "audio/flac",
        "audio/x-flac":

        return DetectAudioType(a.Data) != ""

    default:
        return false
    }
}

type ParsedEmail struct {
	Text        string
	HTML        string
	Attachments []Attachment
    InlineImages map[string][]byte
    References []string
}

func ParseEmail(raw []byte) (*ParsedEmail, error) {

    defer LogDuration("ParseEmail", time.Now())

	reader, err := mail.CreateReader(bytes.NewReader(raw))

	if err != nil {
		return nil, fmt.Errorf("MIME reader creation failed: %w", err)
	}

	defer reader.Close()

	email := &ParsedEmail{}

    references, err := reader.Header.MsgIDList("References")
    
    if err == nil {
        email.References = references
    }

	for {

		part, err := reader.NextPart()

		if err == io.EOF {
			break
		}

		if err != nil {
			return nil, fmt.Errorf("MIME part retrieval failed: %w", err)
		}

        data, err := io.ReadAll(part.Body)
        
        if err != nil {
            return nil, err
        }

        mediaType, _, mediaErr := mime.ParseMediaType(
            part.Header.Get("Content-Type"),
        )

        contentID := strings.Trim(
            strings.TrimSpace(part.Header.Get("Content-ID")),
            "<>",
        )
        
        if mediaErr == nil &&
            contentID != "" &&
            IsSupportedImageType(mediaType) {
        
            if email.InlineImages == nil {
                email.InlineImages = make(map[string][]byte)
            }
        
            if _, exists := email.InlineImages[contentID]; exists {
                email.InlineImages[contentID] = nil
            } else {
                email.InlineImages[contentID] = data
            }
        }

		switch header := part.Header.(type) {

		case *mail.InlineHeader:

			contentType, _, err := header.ContentType()

			if err != nil {
				return nil, err
			}

			switch contentType {

			case "text/plain":
				email.Text += string(data)

			case "text/html":
				email.HTML += string(data)

            case "text/calendar":

                 // Expose inline calendar data as a downloadable
                 // attachment instead of discarding it.
                 email.Attachments = append(
                     email.Attachments,
                     Attachment{
                         Filename:    "invitation.ics",
                         ContentType: "text/calendar",
                         Data:        data,
                     },
                 )

            case "text/vcard", "text/x-vcard":
            
                // Expose inline contact cards as downloadable attachments.
                email.Attachments = append(
                    email.Attachments,
                    Attachment{
                        Filename:    "contact.vcf",
                        ContentType: contentType,
                        Data:        data,
                    },
                )

			}

		case *mail.AttachmentHeader:

			filename, err := header.Filename()

			if err != nil {
				return nil, err
			}

			contentType, _, err := header.ContentType()

			if err != nil {
				return nil, err
			}

			email.Attachments = append(
				email.Attachments,
				Attachment{
					Filename:    filename,
					ContentType: contentType,
					Data:        data,
				},
			)
		}
	}

	return email, nil
}

func IsSupportedImageType(mediaType string) bool {

    switch mediaType {

    case "image/png",
        "image/jpeg",
        "image/gif",
        "image/webp",
        "image/bmp",
        "image/x-ms-bmp",
        "image/tiff",
        "image/avif",
        "image/heic",
        "image/heif":

        return true

    default:

        return false
    }
}




