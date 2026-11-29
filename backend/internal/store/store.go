package store

import (
	"context"
	"errors"
	"time"

	"github.com/babelsuite/babelsuite/internal/domain"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrDuplicate = errors.New("already exists")
)

type Store interface {
	CreateWorkspace(ctx context.Context, workspace *domain.Workspace) error
	DeleteWorkspace(ctx context.Context, id string) error
	GetWorkspaceByID(ctx context.Context, id string) (*domain.Workspace, error)
	GetWorkspaceBySlug(ctx context.Context, slug string) (*domain.Workspace, error)

	CreateUser(ctx context.Context, user *domain.User) error
	GetUserByID(ctx context.Context, id string) (*domain.User, error)
	GetUserByEmail(ctx context.Context, email string) (*domain.User, error)
	GetUserByUsername(ctx context.Context, username string) (*domain.User, error)
	// HasAdmin reports whether any account is an admin.
	HasAdmin(ctx context.Context) (bool, error)
	// UpdatePassword stores a password its owner chose, which ends any
	// requirement to change it.
	UpdatePassword(ctx context.Context, userID, passHash string) error
	// SetTemporaryPassword stores a password the server generated, which its
	// owner must change.
	SetTemporaryPassword(ctx context.Context, userID, passHash string) error
	StorePasswordResetToken(ctx context.Context, userID, tokenHash string, expiresAt time.Time) error
	ConsumePasswordResetToken(ctx context.Context, tokenHash, newPassHash string) error
	ListFavoritePackageIDs(ctx context.Context, userID string) ([]string, error)
	SaveFavoritePackage(ctx context.Context, favorite *domain.FavoritePackage) error
	RemoveFavoritePackage(ctx context.Context, userID, packageID string) error

	// AcquireLease takes the named lease for owner, or extends it if owner holds
	// it already, until ttl from now. When another owner holds it, held is false
	// and holder names that owner.
	AcquireLease(ctx context.Context, name, owner string, ttl time.Duration) (held bool, holder string, err error)
	// ReleaseLease ends the lease if owner holds it.
	ReleaseLease(ctx context.Context, name, owner string) error

	WriteAuditLog(ctx context.Context, entry *domain.AuditEntry) error

	Close(ctx context.Context) error
}
