package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/isensehostility/whattheclue/internal/auth"
	"github.com/isensehostility/whattheclue/internal/db"
	"github.com/isensehostility/whattheclue/internal/mail"
	"github.com/isensehostility/whattheclue/internal/store"
)

const (
	purposeReset  = "password_reset"
	purposeVerify = "email_verify"
)

var (
	errCredentials   = newErr(http.StatusUnauthorized, "invalid_credentials", "That username or password is not correct.")
	errUsernameTaken = &apiError{Status: http.StatusConflict, Code: "username_taken", Message: "That username is already taken.", Fields: map[string]string{"username": "That username is already taken."}}
	// Deliberately vague: it does not confirm whether an address is registered.
	errRegisterFailed = newErr(http.StatusConflict, "registration_failed", "We couldn't create an account with those details. If you already have an account, sign in or reset your password.")
	errAlreadyIn      = newErr(http.StatusConflict, "already_signed_in", "You are already signed in.")
	errBadToken       = newErr(http.StatusBadRequest, "invalid_token", "This link is invalid or has expired. Please request a new one.")
)

func (s *Server) csrf(token string) string {
	if token == "" {
		return ""
	}
	return auth.CSRFToken(s.cfg.SessionSecret, token)
}

func fieldErr(field string, err error) *apiError {
	return &apiError{Status: http.StatusUnprocessableEntity, Code: "validation", Message: err.Error(), Fields: map[string]string{field: err.Error()}}
}

func (s *Server) handleRegister(r *http.Request, c *reqCtx) (any, error) {
	if !s.cfg.RegistrationEnabled {
		return nil, errRegistration
	}
	if c.user() != nil {
		return nil, errAlreadyIn
	}
	var in struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	username := strings.TrimSpace(in.Username)
	if err := auth.ValidateUsername(username, false); err != nil {
		return nil, fieldErr("username", err)
	}
	email, err := auth.NormalizeEmail(in.Email)
	if err != nil {
		return nil, fieldErr("email", err)
	}
	if err := auth.ValidatePassword(in.Password, username, email); err != nil {
		return nil, fieldErr("password", err)
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	var user *store.User
	err = s.st.Tx(ctx, func(q *store.Queries) error {
		if taken, err := q.UsernameTaken(ctx, username); err != nil {
			return err
		} else if taken {
			return errUsernameTaken
		}
		if _, err := q.GetUserByEmail(ctx, email); err == nil {
			return errRegisterFailed
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		// The account takes over the guest's player, so all guest progress
		// (attempts, streak, today's result) simply becomes the account's.
		u, err := q.CreateUser(ctx, c.session.PlayerID, username, email, hash, "user", false, s.cal.Now())
		if err != nil {
			return err
		}
		user = u
		if !s.cfg.EmailVerificationRequired {
			if err := q.EnsureUserLeaderboardEntry(ctx, u.PlayerID, u.Username, s.cal.Today()); err != nil {
				return err
			}
		} else if err := q.DeleteLeaderboardEntry(ctx, s.cal.Today(), u.PlayerID); err != nil {
			return err
		}
		return s.rotateSession(ctx, q, c, u.PlayerID, &u.ID)
	})
	if err != nil {
		if db.IsUniqueViolation(err) {
			if strings.Contains(db.ConstraintName(err), "username") {
				return nil, errUsernameTaken
			}
			return nil, errRegisterFailed
		}
		return nil, err
	}
	if err := s.commitSession(r, c); err != nil {
		return nil, err
	}
	if s.cfg.EmailVerificationRequired {
		s.sendVerification(user)
	}
	s.log.Info("account registered", "request_id", requestIDFrom(ctx), "user_id", user.ID)
	return created{s.me(c)}, nil
}

func (s *Server) handleLogin(r *http.Request, c *reqCtx) (any, error) {
	var in struct {
		Login    string `json:"login"`
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	login := strings.TrimSpace(in.Login)
	if login == "" || len(login) > 254 || in.Password == "" || len(in.Password) > 512 {
		return nil, errCredentials
	}
	// Per-account limit on top of the per-address limit: slows down guessing
	// one account's password from many addresses.
	if ok, wait := s.limiter.Allow("login:"+strings.ToLower(login), 10, 15*time.Minute); !ok {
		return nil, tooMany(wait, "Too many sign-in attempts for this account. Please wait a few minutes.")
	}
	ctx := r.Context()
	user, err := s.st.GetUserByLogin(ctx, login)
	if errors.Is(err, store.ErrNotFound) {
		auth.BurnPassword(in.Password) // same cost as a real check: no timing oracle
		return nil, errCredentials
	}
	if err != nil {
		return nil, err
	}
	ok, rehash := auth.VerifyPassword(user.PasswordHash, in.Password)
	if !ok {
		return nil, errCredentials
	}
	var merged int64
	err = s.st.Tx(ctx, func(q *store.Queries) error {
		if rehash {
			if h, err := auth.HashPassword(in.Password); err == nil {
				if err := q.UpdatePasswordHashOnly(ctx, user.ID, h); err != nil {
					return err
				}
			}
		}
		// Guest progress made before signing in is merged conservatively:
		// where both exist, the account's own result always wins.
		if c.session != nil && c.session.User == nil && c.session.PlayerID != user.PlayerID {
			n, err := q.MergeGuestIntoAccount(ctx, c.session.PlayerID, user.PlayerID, user.Username, s.cal.Today())
			if err != nil {
				return err
			}
			merged = n
			if s.cfg.EmailVerificationRequired && user.EmailVerifiedAt == nil {
				if err := q.DeleteLeaderboardEntry(ctx, s.cal.Today(), user.PlayerID); err != nil {
					return err
				}
			}
		}
		return s.rotateSession(ctx, q, c, user.PlayerID, &user.ID)
	})
	if err != nil {
		return nil, err
	}
	if err := s.commitSession(r, c); err != nil {
		return nil, err
	}
	s.log.Info("signed in", "request_id", requestIDFrom(ctx), "user_id", user.ID, "merged_attempts", merged)
	return map[string]any{"me": s.me(c), "merged_attempts": merged}, nil
}

func (s *Server) handleLogout(r *http.Request, c *reqCtx) (any, error) {
	if err := s.st.DeleteSession(r.Context(), auth.HashToken(c.token)); err != nil {
		return nil, err
	}
	s.clearSessionCookie(c.w)
	return noContent{}, nil
}

func (s *Server) handleChangePassword(r *http.Request, c *reqCtx) (any, error) {
	u := c.user()
	if u == nil {
		return nil, errLoginNeeded
	}
	var in struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	ctx := r.Context()
	full, err := s.st.GetUserByID(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	if ok, _ := auth.VerifyPassword(full.PasswordHash, in.Current); !ok {
		return nil, &apiError{Status: http.StatusUnprocessableEntity, Code: "wrong_password", Message: "Your current password is not correct.", Fields: map[string]string{"current_password": "Your current password is not correct."}}
	}
	if err := auth.ValidatePassword(in.New, full.Username, full.Email); err != nil {
		return nil, fieldErr("new_password", err)
	}
	hash, err := auth.HashPassword(in.New)
	if err != nil {
		return nil, err
	}
	err = s.st.Tx(ctx, func(q *store.Queries) error {
		if err := q.UpdatePassword(ctx, full.ID, hash, s.cal.Now()); err != nil {
			return err
		}
		// Every other device is signed out; this one gets a fresh session.
		if err := q.DeleteUserSessions(ctx, full.ID, nil); err != nil {
			return err
		}
		c.token = ""
		return s.rotateSession(ctx, q, c, full.PlayerID, &full.ID)
	})
	if err != nil {
		return nil, err
	}
	if err := s.commitSession(r, c); err != nil {
		return nil, err
	}
	s.log.Info("password changed", "request_id", requestIDFrom(ctx), "user_id", full.ID)
	return s.me(c), nil
}

// sendAsync delivers mail in the background so response time does not reveal
// whether a message was sent.
func (s *Server) sendAsync(kind string, m mail.Message) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.mailer.Send(ctx, m); err != nil {
			s.log.Error("sending email failed", "kind", kind, "error", err.Error())
		}
	}()
}

func (s *Server) sendVerification(u *store.User) {
	if !s.mailer.Enabled() {
		return
	}
	token, hash, err := auth.NewToken()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.st.CreateAuthToken(ctx, hash, u.ID, purposeVerify, s.cal.Now().Add(48*time.Hour)); err != nil {
		s.log.Error("create verification token", "error", err)
		return
	}
	// The token travels in the URL fragment, which browsers never send to servers or proxies.
	link := fmt.Sprintf("%s/verify-email#token=%s", s.cfg.PublicBase(), token)
	s.sendAsync("verify", mail.Message{
		To:      u.Email,
		Subject: fmt.Sprintf("Confirm your email for %s", s.cfg.AppName),
		Body: fmt.Sprintf("Hi %s,\n\nPlease confirm your email address for %s by opening this link:\n\n%s\n\nThe link is valid for 48 hours. If you did not create an account, you can ignore this message.\n\n— %s\n",
			u.Username, s.cfg.AppName, link, s.cfg.AppName),
	})
}

func (s *Server) handleResetRequest(r *http.Request, c *reqCtx) (any, error) {
	if !s.mailer.Enabled() {
		return nil, errEmailOff
	}
	var in struct {
		Email string `json:"email"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	// The response is identical whether or not the address belongs to an account.
	generic := map[string]any{"ok": true, "message": "If an account exists for that address, we've sent a link to reset the password."}
	email, err := auth.NormalizeEmail(in.Email)
	if err != nil {
		return generic, nil //nolint:nilerr // an invalid address gets the same answer as an unknown one
	}
	if ok, _ := s.limiter.Allow("reset:"+email, 3, time.Hour); !ok {
		return generic, nil
	}
	ctx := r.Context()
	user, err := s.st.GetUserByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) {
		return generic, nil
	}
	if err != nil {
		return nil, err
	}
	token, hash, err := auth.NewToken()
	if err != nil {
		return nil, err
	}
	if err := s.st.CreateAuthToken(ctx, hash, user.ID, purposeReset, s.cal.Now().Add(time.Hour)); err != nil {
		return nil, err
	}
	link := fmt.Sprintf("%s/reset-password#token=%s", s.cfg.PublicBase(), token)
	s.sendAsync("reset", mail.Message{
		To:      user.Email,
		Subject: fmt.Sprintf("Reset your %s password", s.cfg.AppName),
		Body: fmt.Sprintf("Hi %s,\n\nSomeone asked to reset the password of your %s account. To choose a new password, open this link:\n\n%s\n\nThe link is valid for one hour and can be used once. If you did not ask for this, you can ignore this message; your password stays as it is.\n\n— %s\n",
			user.Username, s.cfg.AppName, link, s.cfg.AppName),
	})
	s.log.Info("password reset requested", "request_id", requestIDFrom(ctx), "user_id", user.ID)
	return generic, nil
}

func (s *Server) handleResetConfirm(r *http.Request, c *reqCtx) (any, error) {
	var in struct {
		Token string `json:"token"`
		New   string `json:"new_password"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if !auth.ValidTokenFormat(in.Token) {
		return nil, errBadToken
	}
	if n := len(in.New); n < 10 || n > 512 {
		return nil, fieldErr("new_password", auth.ErrPassword)
	}
	hash, err := auth.HashPassword(in.New)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	var userID string
	err = s.st.Tx(ctx, func(q *store.Queries) error {
		id, err := q.ConsumeAuthToken(ctx, auth.HashToken(in.Token), purposeReset, s.cal.Now())
		if errors.Is(err, store.ErrNotFound) {
			return errBadToken
		}
		if err != nil {
			return err
		}
		u, err := q.GetUserByID(ctx, id)
		if err != nil {
			return err
		}
		// A rejected password rolls the transaction back, so the link stays usable.
		if err := auth.ValidatePassword(in.New, u.Username, u.Email); err != nil {
			return fieldErr("new_password", err)
		}
		if err := q.UpdatePassword(ctx, u.ID, hash, s.cal.Now()); err != nil {
			return err
		}
		// Using the link proves control of the mailbox.
		if u.EmailVerifiedAt == nil {
			if err := q.SetEmailVerified(ctx, u.ID, s.cal.Now()); err != nil {
				return err
			}
		}
		userID = u.ID
		// Sign out everywhere: whoever knew the old password is locked out.
		return q.DeleteUserSessions(ctx, u.ID, nil)
	})
	if err != nil {
		return nil, err
	}
	s.log.Info("password reset completed", "request_id", requestIDFrom(ctx), "user_id", userID)
	return map[string]any{"ok": true}, nil
}

func (s *Server) handleVerifyEmail(r *http.Request, c *reqCtx) (any, error) {
	var in struct {
		Token string `json:"token"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if !auth.ValidTokenFormat(in.Token) {
		return nil, errBadToken
	}
	ctx := r.Context()
	err := s.st.Tx(ctx, func(q *store.Queries) error {
		id, err := q.ConsumeAuthToken(ctx, auth.HashToken(in.Token), purposeVerify, s.cal.Now())
		if errors.Is(err, store.ErrNotFound) {
			return errBadToken
		}
		if err != nil {
			return err
		}
		u, err := q.GetUserByID(ctx, id)
		if err != nil {
			return err
		}
		if err := q.SetEmailVerified(ctx, u.ID, s.cal.Now()); err != nil {
			return err
		}
		return q.EnsureUserLeaderboardEntry(ctx, u.PlayerID, u.Username, s.cal.Today())
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

func (s *Server) handleResendVerification(r *http.Request, c *reqCtx) (any, error) {
	u := c.user()
	if u == nil {
		return nil, errLoginNeeded
	}
	if !s.mailer.Enabled() {
		return nil, errEmailOff
	}
	if u.EmailVerifiedAt != nil {
		return map[string]any{"ok": true}, nil
	}
	if ok, wait := s.limiter.Allow("verify:"+u.ID, 3, time.Hour); !ok {
		return nil, tooMany(wait, "We've already sent you a few emails. Please check your inbox, or try again later.")
	}
	s.sendVerification(u)
	return map[string]any{"ok": true}, nil
}

func (s *Server) handleDeleteAccount(r *http.Request, c *reqCtx) (any, error) {
	u := c.user()
	if u == nil {
		return nil, errLoginNeeded
	}
	var in struct {
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	ctx := r.Context()
	full, err := s.st.GetUserByID(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	if ok, _ := auth.VerifyPassword(full.PasswordHash, in.Password); !ok {
		return nil, &apiError{Status: http.StatusUnprocessableEntity, Code: "wrong_password", Message: "That password is not correct.", Fields: map[string]string{"password": "That password is not correct."}}
	}
	err = s.st.Tx(ctx, func(q *store.Queries) error {
		if full.Role == "admin" {
			n, err := q.CountAdmins(ctx)
			if err != nil {
				return err
			}
			if n <= 1 {
				return newErr(http.StatusConflict, "last_admin", "This is the only administrator account. Promote another administrator before deleting it.")
			}
		}
		// Removes the account, its sessions, results, statistics and leaderboard rows.
		return q.DeletePlayer(ctx, full.PlayerID)
	})
	if err != nil {
		return nil, err
	}
	s.clearSessionCookie(c.w)
	s.log.Info("account deleted", "request_id", requestIDFrom(ctx), "user_id", full.ID)
	return noContent{}, nil
}
