// Package smtpsink is a tiny SMTP server for development and automated tests.
// It accepts every message, delivers nothing, and keeps what it received in
// memory so a test (or a developer) can read it back over HTTP. It is never
// part of a production deployment.
package smtpsink

import (
	"bufio"
	"encoding/json"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	netmail "net/mail"
	"strings"
	"sync"
	"time"
)

// Message is one received email.
type Message struct {
	From    string    `json:"from"`
	To      []string  `json:"to"`
	Subject string    `json:"subject"`
	Body    string    `json:"body"`
	Raw     string    `json:"raw"`
	At      time.Time `json:"at"`
}

// Server is the sink.
type Server struct {
	mu       sync.Mutex
	messages []Message
	ln       net.Listener
	wg       sync.WaitGroup
}

// New creates a sink.
func New() *Server { return &Server{} }

// Listen starts accepting SMTP connections on addr ("127.0.0.1:0" picks a port).
func (s *Server) Listen(addr string) (net.Addr, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	s.ln = ln
	s.wg.Go(func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			s.wg.Go(func() { s.serve(conn) })
		}
	})
	return ln.Addr(), nil
}

// Close stops the sink.
func (s *Server) Close() {
	if s.ln != nil {
		_ = s.ln.Close()
	}
	s.wg.Wait()
}

// Messages returns a copy of everything received so far.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Message(nil), s.messages...)
}

// Reset forgets all messages.
func (s *Server) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = nil
}

// Handler exposes the received messages: GET /messages lists them (optionally
// filtered with ?to=address) and DELETE /messages clears them.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /messages", func(w http.ResponseWriter, r *http.Request) {
		to := strings.ToLower(r.URL.Query().Get("to"))
		out := []Message{}
		for _, m := range s.Messages() {
			if to == "" || strings.Contains(strings.ToLower(strings.Join(m.To, ",")), to) {
				out = append(out, m)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("DELETE /messages", func(w http.ResponseWriter, _ *http.Request) {
		s.Reset()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	return mux
}

func address(arg string) string {
	arg = strings.TrimSpace(arg)
	if i := strings.IndexByte(arg, '<'); i >= 0 {
		if j := strings.IndexByte(arg[i:], '>'); j > 0 {
			return arg[i+1 : i+j]
		}
	}
	return strings.Fields(arg + " ")[0]
}

func (s *Server) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	r := bufio.NewReader(conn)
	reply := func(line string) { _, _ = io.WriteString(conn, line+"\r\n") }
	reply("220 smtpsink ready")
	var msg Message
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		verb, arg, _ := strings.Cut(line, ":")
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
			reply("250-smtpsink")
			reply("250 8BITMIME")
		case strings.EqualFold(verb, "MAIL FROM"):
			msg = Message{From: address(arg)}
			reply("250 OK")
		case strings.EqualFold(verb, "RCPT TO"):
			msg.To = append(msg.To, address(arg))
			reply("250 OK")
		case upper == "DATA":
			reply("354 End data with <CR><LF>.<CR><LF>")
			var raw strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" || l == ".\n" {
					break
				}
				raw.WriteString(strings.TrimPrefix(l, "."))
			}
			msg.Raw, msg.At = raw.String(), time.Now().UTC()
			msg.Subject, msg.Body = parse(msg.Raw)
			s.mu.Lock()
			s.messages = append(s.messages, msg)
			s.mu.Unlock()
			msg = Message{}
			reply("250 OK: queued")
		case upper == "RSET":
			msg = Message{}
			reply("250 OK")
		case upper == "NOOP":
			reply("250 OK")
		case upper == "QUIT":
			reply("221 Bye")
			return
		default:
			reply("502 Command not implemented")
		}
	}
}

// parse extracts the decoded subject and body of a message.
func parse(raw string) (subject, body string) {
	m, err := netmail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		return "", raw
	}
	subject = m.Header.Get("Subject")
	if dec, err := new(mime.WordDecoder).DecodeHeader(subject); err == nil {
		subject = dec
	}
	var rd io.Reader = m.Body
	if strings.EqualFold(m.Header.Get("Content-Transfer-Encoding"), "quoted-printable") {
		rd = quotedprintable.NewReader(rd)
	}
	b, _ := io.ReadAll(rd)
	return subject, strings.ReplaceAll(string(b), "\r\n", "\n")
}
