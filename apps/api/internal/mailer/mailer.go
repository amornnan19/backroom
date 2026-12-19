// Package mailer sends the few emails the API needs. Real delivery is a later
// issue: for now a mailer either logs the link (development) or does nothing.
package mailer

import (
	"context"
	"log/slog"
)

// Mailer sends mail. Implementations must not log the recipient address; the
// development Log mailer logs the link, which is its only job.
type Mailer interface {
	// SendPasswordReset sends the link that lets the recipient choose a new
	// password.
	SendPasswordReset(ctx context.Context, to, link string) error
	// SendInvitation sends the link that lets the recipient create their
	// account.
	SendInvitation(ctx context.Context, to, inviteeName, branchName, link string) error
}

// Log writes the reset link to the log at info level. It exists so a developer
// can follow the link locally, and is refused in production by config.
type Log struct{ Logger *slog.Logger }

func (m Log) SendPasswordReset(ctx context.Context, _, link string) error {
	m.Logger.InfoContext(ctx, "password reset link (development mailer)", "link", link)
	return nil
}

func (m Log) SendInvitation(ctx context.Context, _, _, _, link string) error {
	m.Logger.InfoContext(ctx, "invitation link (development mailer)", "link", link)
	return nil
}

// None is the default. It logs that mail is not configured, without the link.
type None struct{ Logger *slog.Logger }

func (m None) SendPasswordReset(ctx context.Context, _, _ string) error {
	m.Logger.WarnContext(ctx, "password reset requested but no mailer is configured (set MAILER)")
	return nil
}

func (m None) SendInvitation(ctx context.Context, _, _, _, _ string) error {
	m.Logger.WarnContext(ctx, "invitation created but no mailer is configured (set MAILER)")
	return nil
}

// New returns the mailer named by the MAILER setting: "log" or "none".
func New(name string, log *slog.Logger) Mailer {
	if name == "log" {
		return Log{Logger: log}
	}
	return None{Logger: log}
}
