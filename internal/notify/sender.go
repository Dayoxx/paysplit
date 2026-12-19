package notify

import (
	"errors"
	"fmt"
)

// Settings holds the email options from the environment.
type Settings struct {
	Transport string // "smtp" (default) or "api"
	Host      string
	Port      string
	User      string
	Password  string // the SMTP password, which is also the ZeptoMail send mail token
	From      string
	APIURL    string
}

// NewSender returns the configured sender, or an error that says what is missing.
func NewSender(s Settings) (Sender, error) {
	if s.Password == "" || s.From == "" {
		return nil, errors.New("SMTP_PASSWORD and SMTP_FROM are required")
	}
	switch s.Transport {
	case "", "smtp":
		if s.Host == "" {
			return nil, errors.New("SMTP_HOST is required")
		}
		port, user := s.Port, s.User
		if port == "" {
			port = "587"
		}
		if user == "" {
			user = "emailapikey"
		}
		return &SMTPSender{Host: s.Host, Port: port, User: user, Password: s.Password, From: s.From}, nil
	case "api":
		return &ZeptoAPISender{URL: s.APIURL, Token: s.Password, From: s.From}, nil
	}
	return nil, fmt.Errorf("EMAIL_TRANSPORT must be smtp or api, got %q", s.Transport)
}
