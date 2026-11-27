package server

import (
	"fmt"
	"html"
	"net/mail"
	"os"
	"strings"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/mailer"
)

// Mail goes out through SMTP set from the environment, so the key lives
// in the deploy, not in the database or the repo:
//
//	CHIT_SMTP_PASSWORD  the provider's key; mail is off without it
//	CHIT_SMTP_HOST      default smtp.resend.com
//	CHIT_SMTP_PORT      default 465 (implicit TLS)
//	CHIT_SMTP_USER      default resend
//	CHIT_MAIL_FROM      default noreply@chit.lastra.us
//	CHIT_PUBLIC_URL     the address links in mail point at
func configureMail(app core.App) error {
	pw := os.Getenv("CHIT_SMTP_PASSWORD")
	if pw == "" {
		return nil
	}
	s := app.Settings()
	s.SMTP.Enabled = true
	s.SMTP.Host = envOr("CHIT_SMTP_HOST", "smtp.resend.com")
	s.SMTP.Port = 465
	if p := os.Getenv("CHIT_SMTP_PORT"); p != "" {
		if _, err := fmt.Sscan(p, &s.SMTP.Port); err != nil {
			return fmt.Errorf("CHIT_SMTP_PORT: %w", err)
		}
	}
	s.SMTP.TLS = s.SMTP.Port == 465
	s.SMTP.Username = envOr("CHIT_SMTP_USER", "resend")
	s.SMTP.Password = pw
	s.Meta.SenderName = "chit"
	s.Meta.SenderAddress = envOr("CHIT_MAIL_FROM", "noreply@chit.lastra.us")
	s.Meta.AppName = "chit"
	if u := os.Getenv("CHIT_PUBLIC_URL"); u != "" {
		s.Meta.AppURL = strings.TrimRight(u, "/")
	}
	return app.Save(s)
}

// mailReady says whether mail can go out. PocketBase falls back to the
// host's sendmail when SMTP is off, which a container doesn't have.
func mailReady(app core.App) bool {
	return app.Settings().SMTP.Enabled
}

// publicURL is where links in mail and invites point: the configured
// address, else the one this request came in on.
func publicURL(e *core.RequestEvent) string {
	if u := os.Getenv("CHIT_PUBLIC_URL"); u != "" {
		return strings.TrimRight(u, "/")
	}
	scheme := "http"
	if e.Request.TLS != nil || e.Request.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + e.Request.Host
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}

// sendInvite emails an invite link. Replies go to whoever sent it.
func sendInvite(app core.App, inviter *core.Record, to, link, noteTitle string) error {
	who := displayName(inviter)
	subject := who + " invited you to chit"
	lead := who + " invited you to chit, the notes and lists app your household shares."
	if noteTitle != "" {
		subject = who + " shared “" + noteTitle + "” with you on chit"
		lead = who + " shared “" + noteTitle + "” with you on chit, the notes and lists app your household shares."
	}
	text := lead + "\n\nJoin here:\n" + link + "\n\nThe link works for 7 days. If you weren't expecting this, you can ignore it.\n"

	e := html.EscapeString
	body := `<!doctype html><html><body style="margin:0;padding:32px 16px;background:#f4f8ec;font-family:-apple-system,'Segoe UI',Roboto,sans-serif;color:#1c2414">
<table role="presentation" width="100%" cellspacing="0" cellpadding="0"><tr><td align="center">
<table role="presentation" width="100%" cellspacing="0" cellpadding="0" style="max-width:480px;background:#ffffff;border-radius:24px;padding:32px">
<tr><td style="font-size:28px;font-weight:700;color:#314f0f;padding-bottom:16px">chit</td></tr>
<tr><td style="font-size:17px;line-height:1.5;padding-bottom:24px">` + e(lead) + `</td></tr>
<tr><td style="padding-bottom:24px"><a href="` + e(link) + `" style="display:inline-block;background:#4f7a26;color:#ffffff;text-decoration:none;font-weight:600;font-size:16px;padding:14px 28px;border-radius:999px">Join chit</a></td></tr>
<tr><td style="font-size:14px;line-height:1.5;color:#5b6b4c">The link works for 7 days. If the button doesn't work, open this address:<br><a href="` + e(link) + `" style="color:#3e6219;word-break:break-all">` + e(link) + `</a></td></tr>
<tr><td style="font-size:13px;line-height:1.5;color:#7a8670;padding-top:24px">If you weren't expecting this, you can ignore it.</td></tr>
</table></td></tr></table></body></html>`

	s := app.Settings()
	msg := &mailer.Message{
		From:    mail.Address{Name: s.Meta.SenderName, Address: s.Meta.SenderAddress},
		To:      []mail.Address{{Address: to}},
		Subject: subject,
		HTML:    body,
		Text:    text,
	}
	if addr := inviter.Email(); addr != "" {
		msg.Headers = map[string]string{"Reply-To": (&mail.Address{Name: who, Address: addr}).String()}
	}
	return app.NewMailClient().Send(msg)
}
