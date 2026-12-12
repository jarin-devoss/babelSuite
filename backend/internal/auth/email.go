package auth

import (
	"fmt"
	"net/mail"
	"net/smtp"
	"strings"
)

// resetMail builds the reset message. Both addresses are parsed, and one that
// does not parse is refused rather than cleaned up, so nothing in an address can
// add a header or a recipient.
func resetMail(from, to, resetLink string) (sender, recipient string, message []byte, err error) {
	parsedFrom, err := mail.ParseAddress(from)
	if err != nil {
		return "", "", nil, fmt.Errorf("the sender address is not valid: %w", err)
	}
	parsedTo, err := mail.ParseAddress(to)
	if err != nil {
		return "", "", nil, fmt.Errorf("the recipient address is not valid: %w", err)
	}
	msg := fmt.Sprintf(
		"To: %s\r\nFrom: %s\r\nSubject: Reset your BabelSuite password\r\n\r\n"+
			"Click the link below to reset your password. It expires in 15 minutes.\r\n\r\n%s\r\n\r\n"+
			"If you did not request a password reset, you can ignore this email.",
		parsedTo.String(), parsedFrom.String(), resetLink,
	)
	return parsedFrom.Address, parsedTo.Address, []byte(msg), nil
}

func sendPasswordResetEmail(cfg SMTPConfig, toEmail, resetLink string) error {
	sender, recipient, message, err := resetMail(cfg.From, toEmail, resetLink)
	if err != nil {
		return err
	}
	port := cfg.Port
	if port == 0 {
		port = 587
	}
	addr := fmt.Sprintf("%s:%d", cfg.Host, port)

	var auth smtp.Auth
	if strings.TrimSpace(cfg.Username) != "" {
		auth = smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)
	}

	return smtp.SendMail(addr, auth, sender, []string{recipient}, message)
}
