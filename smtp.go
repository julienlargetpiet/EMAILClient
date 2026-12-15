package main

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

type SMTPConfig struct {
	Host     string
	Port     string
	User     string
	Password string
}

func SendMail(
	config SMTPConfig,
	from string,
	to []string,
	message io.Reader,
) error {

	addr := net.JoinHostPort(config.Host, config.Port)

	client, err := smtp.DialStartTLS(addr, &tls.Config{
		ServerName: config.Host,
		MinVersion: tls.VersionTLS12,
	})

	if err != nil {
		return fmt.Errorf("SMTP connection failed: %w", err)
	}

	defer client.Close()

	auth := sasl.NewPlainClient(
		"",
		config.User,
		config.Password,
	)

	if err := client.Auth(auth); err != nil {
		return fmt.Errorf("SMTP authentication failed: %w", err)
	}

	if err := client.SendMail(from, to, message); err != nil {
		return fmt.Errorf("SMTP submission failed: %w", err)
	}

	_ = client.Quit()

	return nil
}


