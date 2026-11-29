package domain

import "time"

type AuditEntry struct {
	RequestID   string    `json:"requestId"   bson:"request_id"`
	Method      string    `json:"method"      bson:"method"`
	Path        string    `json:"path"        bson:"path"`
	Route       string    `json:"route"       bson:"route"`
	Status      int       `json:"status"      bson:"status"`
	DurationMs  int64     `json:"durationMs"  bson:"duration_ms"`
	RemoteAddr  string    `json:"remoteAddr"  bson:"remote_addr"`
	UserID      string    `json:"userId"      bson:"user_id"`
	WorkspaceID string    `json:"workspaceId" bson:"workspace_id"`
	CreatedAt   time.Time `json:"createdAt"   bson:"created_at"`
}

type User struct {
	UserID      string    `json:"userId" bson:"user_id"`
	WorkspaceID string    `json:"workspaceId" bson:"workspace_id"`
	Username    string    `json:"username" bson:"username"`
	Email       string    `json:"email" bson:"email"`
	FullName    string    `json:"fullName" bson:"full_name"`
	IsAdmin     bool      `json:"isAdmin" bson:"is_admin"`
	PassHash    string    `json:"-" bson:"pass_hash"`
	CreatedAt   time.Time `json:"createdAt" bson:"created_at"`
	// PasswordChangeRequired is set on an account whose password the server
	// generated, until its owner chooses one.
	PasswordChangeRequired bool `json:"passwordChangeRequired,omitempty" bson:"password_change_required"`
}

type Workspace struct {
	WorkspaceID string    `json:"workspaceId" bson:"workspace_id"`
	Slug        string    `json:"slug" bson:"slug"`
	Name        string    `json:"name" bson:"name"`
	CreatedAt   time.Time `json:"createdAt" bson:"created_at"`
}

