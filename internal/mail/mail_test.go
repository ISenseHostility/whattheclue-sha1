package mail_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/isensehostility/whattheclue/internal/mail"
	"github.com/isensehostility/whattheclue/internal/mail/smtpsink"
	"github.com/isensehostility/whattheclue/internal/testutil"
)

func sink(t *testing.T) (*smtpsink.Server, string, string) {
	t.Helper()
	s := smtpsink.New()
	addr, err := s.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	host, port, _ := net.SplitHostPort(addr.String())
	return s, host, port
}

func TestDisabledWithoutSMTP(t *testing.T) {
	m, err := mail.New(testutil.Config(t))
	if err != nil {
		t.Fatal(err)
	}
	if m.Enabled() {
		t.Fatal("mail is enabled without SMTP_HOST")
	}
	if err := m.Send(context.Background(), mail.Message{To: "a@example.test"}); !errors.Is(err, mail.ErrDisabled) {
		t.Errorf("err = %v", err)
	}
}

func TestSMTPDelivery(t *testing.T) {
	s, host, port := sink(t)
	cfg := testutil.Config(t, "SMTP_HOST="+host, "SMTP_PORT="+port, "SMTP_TLS=none", "SMTP_FROM=WhatTheClue <no-reply@whattheclue.example>")
	m, err := mail.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Enabled() {
		t.Fatal("mail is not enabled")
	}
	body := "Hi Zoë,\n\nOpen this link:\n\nhttps://whattheclue.example/reset-password#token=" + strings.Repeat("Ab3_-", 9) + "\n\n.leading dot line\n— WhatTheClue\n"
	if err := m.Send(context.Background(), mail.Message{To: "zoe@example.test", Subject: "Reset your WhatTheClue password — één", Body: body}); err != nil {
		t.Fatal(err)
	}
	got := s.Messages()
	if len(got) != 1 {
		t.Fatalf("%d messages", len(got))
	}
	msg := got[0]
	if msg.From != "no-reply@whattheclue.example" || len(msg.To) != 1 || msg.To[0] != "zoe@example.test" {
		t.Errorf("envelope = %q → %v", msg.From, msg.To)
	}
	if msg.Subject != "Reset your WhatTheClue password — één" {
		t.Errorf("subject = %q", msg.Subject)
	}
	if msg.Body != body {
		t.Errorf("body was altered in transit:\n%q\nwant\n%q", msg.Body, body)
	}
	for _, header := range []string{"From: WhatTheClue <no-reply@whattheclue.example>", "To: zoe@example.test", "MIME-Version: 1.0", "Content-Type: text/plain; charset=utf-8", "Message-ID: <", "Date: ", "Auto-Submitted: auto-generated"} {
		if !strings.Contains(msg.Raw, header) {
			t.Errorf("raw message lacks %q", header)
		}
	}
	// The long token must survive line wrapping.
	if !strings.Contains(msg.Body, "#token="+strings.Repeat("Ab3_-", 9)+"\n") {
		t.Error("the link was broken by line wrapping")
	}
}

func TestHeaderInjectionIsNeutralised(t *testing.T) {
	s, host, port := sink(t)
	cfg := testutil.Config(t, "SMTP_HOST="+host, "SMTP_PORT="+port, "SMTP_TLS=none", "SMTP_FROM=no-reply@whattheclue.example")
	m, _ := mail.New(cfg)
	err := m.Send(context.Background(), mail.Message{To: "victim@example.test", Subject: "Hello\r\nBcc: attacker@example.test\r\n\r\nInjected body", Body: "Real body"})
	if err != nil {
		t.Fatal(err)
	}
	msg := s.Messages()[0]
	if len(msg.To) != 1 {
		t.Errorf("recipients = %v", msg.To)
	}
	head, _, _ := strings.Cut(msg.Raw, "\r\n\r\n")
	for _, line := range strings.Split(head, "\r\n") {
		if strings.HasPrefix(strings.ToLower(line), "bcc:") {
			t.Errorf("an injected header line reached the message: %q", line)
		}
	}
	if strings.TrimRight(msg.Body, "\n") != "Real body" {
		t.Errorf("body = %q", msg.Body)
	}
	// A recipient that is not a single address is refused outright.
	for _, to := range []string{"a@example.test\r\nBcc: b@example.test", "not an address", ""} {
		if err := m.Send(context.Background(), mail.Message{To: to, Subject: "x", Body: "y"}); err == nil {
			t.Errorf("recipient %q was accepted", to)
		}
	}
}

func TestCredentialsAreNeverSentInTheClear(t *testing.T) {
	s, host, port := sink(t)
	cfg := testutil.Config(t, "SMTP_HOST="+host, "SMTP_PORT="+port, "SMTP_TLS=none", "SMTP_FROM=no-reply@whattheclue.example",
		"SMTP_USERNAME=mailer", "SMTP_PASSWORD=super-secret-smtp-password")
	m, _ := mail.New(cfg)
	err := m.Send(context.Background(), mail.Message{To: "a@example.test", Subject: "x", Body: "y"})
	if err == nil || !strings.Contains(err.Error(), "without TLS") {
		t.Fatalf("err = %v", err)
	}
	if len(s.Messages()) != 0 {
		t.Error("a message was sent anyway")
	}

	// STARTTLS is required by default; a server that does not offer it is refused.
	cfg = testutil.Config(t, "SMTP_HOST="+host, "SMTP_PORT="+port, "SMTP_FROM=no-reply@whattheclue.example")
	m, _ = mail.New(cfg)
	if err := m.Send(context.Background(), mail.Message{To: "a@example.test", Subject: "x", Body: "y"}); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Errorf("plain server with starttls mode: %v", err)
	}
}

func TestUnreachableRelayReturnsAnError(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	_ = ln.Close()
	cfg := testutil.Config(t, "SMTP_HOST=127.0.0.1", "SMTP_PORT="+port, "SMTP_TLS=none", "SMTP_FROM=no-reply@whattheclue.example")
	m, _ := mail.New(cfg)
	if err := m.Send(context.Background(), mail.Message{To: "a@example.test", Subject: "x", Body: "y"}); err == nil {
		t.Error("no error from an unreachable relay")
	}
}

func TestMemoryMailer(t *testing.T) {
	var m mail.Memory
	for i := range 3 {
		_ = m.Send(context.Background(), mail.Message{To: fmt.Sprintf("u%d@example.test", i)})
	}
	if last, ok := m.Last(); !ok || last.To != "u2@example.test" || len(m.All()) != 3 {
		t.Errorf("last = %+v", last)
	}
}
