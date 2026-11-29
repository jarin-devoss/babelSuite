package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/babelsuite/babelsuite/internal/domain"
	"github.com/babelsuite/babelsuite/internal/store"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

// AdminSeed is what the first admin account is made from.
type AdminSeed struct {
	Email    string
	Password string
	// FrontendURL gives the account its address when Email is empty.
	FrontendURL string
	// PasswordAuth is false when nobody can sign in with a password, so none is
	// generated.
	PasswordAuth bool
	// Announce receives a generated password, once. Standard error when nil: not
	// the logger, whose records may be exported to a collector.
	Announce io.Writer
}

// Seed creates the first admin account. With no password set it generates one,
// shows it and requires it to be changed at the first sign-in. Until it is, each
// start generates and shows another, so one missed in a log locks nobody out.
func Seed(ctx context.Context, st store.Store, seed AdminSeed) {
	email := strings.TrimSpace(strings.ToLower(seed.Email))
	password := strings.TrimSpace(seed.Password)
	generate := password == ""
	switch {
	case generate && !seed.PasswordAuth:
		return
	case !generate && isWeakPassword(password):
		slog.Warn("seed: ADMIN_PASSWORD is weak; use at least 12 characters and not a common one")
	}

	if generate && renewTemporaryPassword(ctx, st, seed, email) {
		return
	}

	// A missing value is only filled in on an install that has no admin, so an
	// upgrade never gains an account.
	if generate || email == "" {
		exists, err := st.HasAdmin(ctx)
		if err != nil {
			slog.Error("seed: look for an admin", "error", err)
			return
		}
		if exists {
			return
		}
	}
	if email == "" {
		email = "admin@" + frontendHost(seed.FrontendURL)
	}

	if _, err := st.GetUserByEmail(ctx, email); err == nil {
		if generate {
			slog.Warn("seed: there is no admin, and the account that has the admin address is not one", "email", email)
		}
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		slog.Error("seed: check email", "error", err)
		return
	}

	if generate {
		generated, err := generatePassword()
		if err != nil {
			slog.Error("seed: generate password", "error", err)
			return
		}
		password = generated
	}
	if !createAdmin(ctx, st, email, password, generate) {
		return
	}
	slog.Info("seed: admin account created", "email", email)
	if generate {
		announce(seed, email, password)
	}
}

// announce shows a generated password.
func announce(seed AdminSeed, email, password string) {
	out := seed.Announce
	if out == nil {
		out = os.Stderr
	}
	fmt.Fprintf(out, "\n  Sign in as %s with the password %s\n  You will be asked to choose your own. Until then each start shows a new one.\n\n", email, password)
}

// renewTemporaryPassword gives the seeded admin a new generated password when it
// still has one nobody has replaced, and reports whether it did.
func renewTemporaryPassword(ctx context.Context, st store.Store, seed AdminSeed, email string) bool {
	if email == "" {
		email = "admin@" + frontendHost(seed.FrontendURL)
	}
	user, err := st.GetUserByEmail(ctx, email)
	if err != nil || !user.IsAdmin || !user.PasswordChangeRequired {
		return false
	}
	password, err := generatePassword()
	if err != nil {
		slog.Error("seed: generate password", "error", err)
		return true
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		slog.Error("seed: hash password", "error", err)
		return true
	}
	if err := st.SetTemporaryPassword(ctx, user.UserID, string(hash)); err != nil {
		slog.Error("seed: renew the generated password", "error", err)
		return true
	}
	slog.Info("seed: the generated password was not changed, so it was replaced", "email", email)
	announce(seed, email, password)
	return true
}

// frontendHost is the host of the frontend's address, or localhost: an IP
// address does not make a usable e-mail address.
func frontendHost(frontendURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(frontendURL))
	if err != nil || parsed.Hostname() == "" || net.ParseIP(parsed.Hostname()) != nil {
		return "localhost"
	}
	return strings.ToLower(parsed.Hostname())
}

func createAdmin(ctx context.Context, st store.Store, email, password string, mustChange bool) bool {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		slog.Error("seed: hash password", "error", err)
		return false
	}

	baseUsername := usernameBase("", email)
	if baseUsername == "" {
		baseUsername = "admin"
	}

	workspace, err := createSeedWorkspace(ctx, st, baseUsername)
	if err != nil {
		slog.Error("seed: create workspace", "error", err)
		return false
	}

	for attempt := 0; attempt < 5; attempt++ {
		loginUsername := baseUsername
		if attempt > 0 {
			loginUsername = loginUsername + "-" + uuid.NewString()[:6]
		}

		user := &domain.User{
			UserID:      uuid.NewString(),
			WorkspaceID: workspace.WorkspaceID,
			Username:    loginUsername,
			Email:       email,
			FullName:    "Administrator",
			IsAdmin:     true,
			PassHash:    string(hash),
			CreatedAt:   time.Now().UTC(),

			PasswordChangeRequired: mustChange,
		}

		if err := st.CreateUser(ctx, user); err != nil {
			if errors.Is(err, store.ErrDuplicate) {
				continue
			}
			slog.Error("seed: create user", "error", err)
			_ = st.DeleteWorkspace(ctx, workspace.WorkspaceID)
			return false
		}

		return true
	}

	// Another replica starting at the same time may have taken the address.
	slog.Warn("seed: create user", "error", store.ErrDuplicate)
	_ = st.DeleteWorkspace(ctx, workspace.WorkspaceID)
	return false
}

func createSeedWorkspace(ctx context.Context, st store.Store, username string) (*domain.Workspace, error) {
	baseSlug := username
	if baseSlug == "" {
		baseSlug = "admin"
	}

	for attempt := 0; attempt < 5; attempt++ {
		slug := baseSlug
		if attempt > 0 {
			slug = slug + "-" + uuid.NewString()[:6]
		}

		workspace := &domain.Workspace{
			WorkspaceID: uuid.NewString(),
			Slug:        slug,
			Name:        "Admin workspace",
			CreatedAt:   time.Now().UTC(),
		}
		if err := st.CreateWorkspace(ctx, workspace); err != nil {
			if errors.Is(err, store.ErrDuplicate) {
				continue
			}
			return nil, err
		}
		return workspace, nil
	}

	return nil, store.ErrDuplicate
}
