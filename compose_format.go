package main

import (
    "bytes"
    "fmt"

    "github.com/yuin/goldmark"
    "github.com/yuin/goldmark/extension"

    "github.com/inbucket/html2text"
)

var markdownRenderer = goldmark.New(
    goldmark.WithExtensions(
        extension.GFM,
    ),
)

func FormatEmailBody(
    source string,
    format string,
) (string, string, error) {

    switch format {

    case "plain":

        return source, "", nil

    case "markdown":

        var buffer bytes.Buffer

        err := markdownRenderer.Convert(
            []byte(source),
            &buffer,
        )

        if err != nil {
            return "", "", fmt.Errorf(
                "Markdown conversion failed: %w",
                err,
            )
        }

        return source, buffer.String(), nil

    case "html":

        text, err := html2text.FromString(source)

        if err != nil {
            return "", "", fmt.Errorf(
                "HTML conversion failed: %w",
                err,
            )
        }

        return text, source, nil

    default:

        return "", "", fmt.Errorf(
            "Unsupported composition format",
        )
    }
}



