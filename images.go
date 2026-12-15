package main

import (
    "bytes"
    "encoding/base64"
    "image"
    _ "image/jpeg"
    "image/png"
    "io"
    "net/url"
    "strings"
    "net"

    _ "golang.org/x/image/bmp"
    _ "golang.org/x/image/webp"
    _ "golang.org/x/image/tiff"

    "github.com/gen2brain/gav1d/avif"
    "github.com/gen2brain/h265/heic"

    "golang.org/x/net/html"
)

const (
    MaxInlineImageSize      = 2 * 1024 * 1024
    MaxInlineImageDimension = 2048
)

const (
    MaxInlineImages      = 8
    MaxInlineImagesTotal = 8 * 1024 * 1024
)

const MaxRemoteImages = 50

func ImageToPNG(data []byte) []byte {

    if len(data) == 0 || len(data) > MaxInlineImageSize {
        return nil
    }

    config, format, err := image.DecodeConfig(
        bytes.NewReader(data),
    )

    if err != nil {
        return nil
    }

    switch format {
    
    case "png", "jpeg", "gif", "webp", "bmp", "tiff",
         "avif", "heic":
    
        // Supported image format.
    
    default:
        return nil
    }

    if config.Width <= 0 ||
        config.Height <= 0 ||
        config.Width > MaxInlineImageDimension ||
        config.Height > MaxInlineImageDimension {

        return nil
    }

    var img image.Image
    
    maxPixels := MaxInlineImageDimension *
        MaxInlineImageDimension
    
    switch format {
    
    case "avif":
    
        img, err = avif.Decode(
            bytes.NewReader(data),
            avif.Options{
                FrameSizeLimit: maxPixels,
                AutoRotate:     true,
            },
        )
    
    case "heic":
    
        img, err = heic.Decode(
            bytes.NewReader(data),
            heic.Options{
                FrameSizeLimit: maxPixels,
                AutoRotate:     true,
                Threads:        1,
            },
        )
    
    default:
    
        img, _, err = image.Decode(bytes.NewReader(data))
    }
    
    if err != nil {
        return nil
    }
    
    bounds := img.Bounds()
    
    if bounds.Dx() <= 0 ||
        bounds.Dy() <= 0 ||
        bounds.Dx() > MaxInlineImageDimension ||
        bounds.Dy() > MaxInlineImageDimension {
    
        return nil
    }

    var buffer bytes.Buffer

    if err := png.Encode(&buffer, img); err != nil {
        return nil
    }

    if buffer.Len() > MaxInlineImageSize {
        return nil
    }

    return buffer.Bytes()
}

func ImageToDataURL(data []byte) string {

    pngData := ImageToPNG(data)

    if len(pngData) == 0 {
        return ""
    }

    return "data:image/png;base64," +
        base64.StdEncoding.EncodeToString(pngData)
}


func ResolveInlineImages(
    raw string,
    images map[string][]byte,
    allowRemote bool,
) (string, error) {

    tokenizer := html.NewTokenizer(strings.NewReader(raw))

    var output strings.Builder

    processed := 0
    totalSize := 0
    remoteCount := 0

    for {

        tokenType := tokenizer.Next()

        switch tokenType {

        case html.ErrorToken:

            if tokenizer.Err() == io.EOF {
                return output.String(), nil
            }

            return "", tokenizer.Err()

        case html.StartTagToken, html.SelfClosingTagToken:

            original := string(tokenizer.Raw())
            token := tokenizer.Token()

            if token.Data != "img" {
                output.WriteString(original)
                continue
            }

            var src string

            // Remove all original source attributes.
            attrs := token.Attr[:0]

            for _, attr := range token.Attr {

                switch attr.Key {

                case "src":
                    src = strings.TrimSpace(attr.Val)

                case "srcset":
                    // Never allow alternative image sources.

                default:
                    attrs = append(attrs, attr)
                }
            }

            token.Attr = attrs

            var data []byte
            var finalSrc string
            
            lowerSrc := strings.ToLower(src)
            
            switch {
            
            case strings.HasPrefix(lowerSrc, "cid:"):
            
                if processed < MaxInlineImages {
            
                    processed++
            
                    contentID, err := url.PathUnescape(src[4:])
            
                    if err == nil {
                        data = images[contentID]
                    }
                }
            
            case strings.HasPrefix(lowerSrc, "data:"):
            
                if processed < MaxInlineImages {
            
                    processed++
            
                    data = DecodeDataImage(src)
                }
            
            case allowRemote && remoteCount < MaxRemoteImages:
            
                finalSrc = ValidateRemoteImageURL(src)
            
                if finalSrc != "" {
                    remoteCount++
                }
            }
            
            // Validate and re-encode local images.
            if len(data) > 0 && totalSize < MaxInlineImagesTotal {
            
                dataURL := ImageToDataURL(data)
            
                if dataURL != "" &&
                    len(dataURL) <= MaxInlineImagesTotal-totalSize {
            
                    finalSrc = dataURL
            
                    totalSize += len(dataURL)
                }
            }
            
            // Reintroduce the validated image source.
            if finalSrc != "" {
            
                token.Attr = append(
                    token.Attr,
                    html.Attribute{
                        Key: "src",
                        Val: finalSrc,
                    },
                )
            }
            
            output.WriteString(token.String())

        default:

            output.Write(tokenizer.Raw())
        }
    }
}

func ValidateRemoteImageURL(raw string) string {

    if strings.ContainsAny(raw, "\\ \t\r\n") {
        return ""
    }

    u, err := url.Parse(raw)

    if err != nil {
        return ""
    }

    if u.Scheme != "https" ||
        u.Hostname() == "" ||
        u.User != nil {

        return ""
    }

    host := strings.ToLower(
        strings.TrimSuffix(u.Hostname(), "."),
    )

    if net.ParseIP(host) != nil {
        return ""
    }

    if !strings.Contains(host, ".") ||
        strings.HasSuffix(host, ".localhost") ||
        strings.HasSuffix(host, ".local") ||
        strings.HasSuffix(host, ".internal") {

        return ""
    }

    if u.Port() != "" && u.Port() != "443" {
        return ""
    }

    return u.String()
}

func DecodeDataImage(src string) []byte {

    header, payload, found := strings.Cut(src, ",")

    if !found {
        return nil
    }

    header = strings.ToLower(header)

    if !strings.HasPrefix(header, "data:") ||
        !strings.HasSuffix(header, ";base64") {

        return nil
    }

    mediaType := strings.TrimPrefix(header, "data:")
    mediaType = strings.TrimSuffix(mediaType, ";base64")

    if !IsSupportedImageType(mediaType) {
        return nil
    }

    if len(payload) == 0 ||
        len(payload) > base64.StdEncoding.EncodedLen(MaxInlineImageSize) {

        return nil
    }

    data, err := base64.StdEncoding.DecodeString(payload)

    if err != nil {
        return nil
    }

    if len(data) > MaxInlineImageSize {
        return nil
    }

    return data
}


