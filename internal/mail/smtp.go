package mail

import (
	"bytes"
	"context"
	"net"
	"time"

	gomail "github.com/wneessen/go-mail"

	"moormail/internal/store"
)

type OutgoingAttachment struct {
	Path        string
	Filename    string
	CID         string
	ContentType string
	Inline      bool
}

type OutgoingMessage struct {
	From        string
	To          []string
	Cc          []string
	Bcc         []string
	FromName    string
	Subject     string
	Text        string
	HTML        string
	ReadReceipt bool
	Priority    string // "", "high"
	InReplyTo   string
	References  string
	Attachments []OutgoingAttachment
}

// buildGoMailMsg 把 OutgoingMessage 组装成 go-mail 的 Msg（供发送与归档复用）。
func buildGoMailMsg(acc *store.Account, msg OutgoingMessage) (*gomail.Msg, error) {
	m := gomail.NewMsg()
	from := msg.From
	if from == "" {
		from = acc.Email
	}
	if msg.FromName != "" {
		if err := m.FromFormat(msg.FromName, from); err != nil {
			if err2 := m.From(from); err2 != nil {
				return nil, err2
			}
		}
	} else if err := m.From(from); err != nil {
		return nil, err
	}
	if len(msg.To) > 0 {
		if err := m.To(msg.To...); err != nil {
			return nil, err
		}
	}
	if len(msg.Cc) > 0 {
		_ = m.Cc(msg.Cc...)
	}
	if len(msg.Bcc) > 0 {
		_ = m.Bcc(msg.Bcc...)
	}
	m.Subject(msg.Subject)
	if msg.ReadReceipt {
		m.SetGenHeader(gomail.Header("Disposition-Notification-To"), from)
	}
	if msg.InReplyTo != "" {
		m.SetGenHeader(gomail.Header("In-Reply-To"), msg.InReplyTo)
	}
	if msg.References != "" {
		m.SetGenHeader(gomail.Header("References"), msg.References)
	}
	if msg.Priority == "high" {
		m.SetGenHeader(gomail.Header("X-Priority"), "1")
		m.SetGenHeader(gomail.Header("Importance"), "high")
	}
	if msg.Text != "" {
		m.SetBodyString(gomail.TypeTextPlain, msg.Text)
	}
	if msg.HTML != "" {
		if msg.Text != "" {
			m.AddAlternativeString(gomail.TypeTextHTML, msg.HTML)
		} else {
			m.SetBodyString(gomail.TypeTextHTML, msg.HTML)
		}
	}
	for _, att := range msg.Attachments {
		if att.Inline {
			opts := []gomail.FileOption{}
			if att.Filename != "" {
				opts = append(opts, gomail.WithFileName(att.Filename))
			}
			if att.CID != "" {
				opts = append(opts, gomail.WithFileContentID(att.CID))
			}
			if att.ContentType != "" {
				opts = append(opts, gomail.WithFileContentType(gomail.ContentType(att.ContentType)))
			}
			m.EmbedFile(att.Path, opts...)
			continue
		}
		if att.Filename != "" {
			m.AttachFile(att.Path, gomail.WithFileName(att.Filename))
		} else {
			m.AttachFile(att.Path)
		}
	}
	return m, nil
}

// BuildRawMessage 生成一封邮件的 RFC822 原始报文（用于 SMTP 发信成功后 APPEND 到 \Sent）。
func BuildRawMessage(acc *store.Account, msg OutgoingMessage) ([]byte, error) {
	m, err := buildGoMailMsg(acc, msg)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if _, err := m.WriteTo(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// SendMail 通过 SMTP 发送一封邮件，支持基础认证与 OAuth2(XOAUTH2)。
func SendMail(acc *store.Account, plainPass string, msg OutgoingMessage) error {
	m, err := buildGoMailMsg(acc, msg)
	if err != nil {
		return err
	}

	opts := []gomail.Option{
		gomail.WithPort(acc.SMTPPort),
		gomail.WithTimeout(30 * time.Second),
	}
	d, derr := NewDialer(resolveProxy(acc.Proxy))
	if derr != nil {
		return derr
	}
	opts = append(opts, gomail.WithDialContextFunc(func(ctx context.Context, network, address string) (net.Conn, error) {
		return d.DialContext(ctx, network, address)
	}))
	if acc.AuthType == "oauth2" {
		opts = append(opts,
			gomail.WithSMTPAuth(gomail.SMTPAuthXOAUTH2),
			gomail.WithUsername(acc.Username),
			gomail.WithPassword(acc.AccessToken),
		)
	} else {
		opts = append(opts,
			gomail.WithSMTPAuth(gomail.SMTPAuthPlain),
			gomail.WithUsername(acc.Username),
			gomail.WithPassword(plainPass),
		)
	}
	if acc.SMTPSSL {
		opts = append(opts, gomail.WithSSL())
	} else {
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSMandatory))
	}

	c, err := gomail.NewClient(acc.SMTPHost, opts...)
	if err != nil {
		return err
	}
	return c.DialAndSend(m)
}
