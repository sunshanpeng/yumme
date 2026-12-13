package application

import "time"

type View struct {
	ID            string `json:"id"`
	WorkspaceID   string `json:"workspaceId"`
	Name          string `json:"name"`
	AddressSuffix string `json:"-"`
	Description   string `json:"description"`
	Status        string `json:"status"`
	// DeployMode is the unified deployment mode (SOURCE, IMAGE or TEMPLATE);
	// only TEMPLATE applications reference a non-empty TemplateID.
	DeployMode      string    `json:"deployMode"`
	TemplateID      string    `json:"templateId,omitempty"`
	Revision        int64     `json:"revision"`
	Capabilities    []string  `json:"capabilities"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
	DeletionReady   bool      `json:"deletionReady,omitempty"`
	DeletionState   string    `json:"deletionState,omitempty"`
	DeletionError   string    `json:"deletionError,omitempty"`
	DeletingVolumes bool      `json:"deletingVolumes,omitempty"`
}

type Page struct {
	Items      []View `json:"items"`
	NextCursor string `json:"nextCursor,omitempty"`
}
type CreateInput struct{ Name, IdempotencyKey, DeployMode, TemplateID string }
type UpdateInput struct {
	Name, Description string
	ExpectedRevision  int64
}

type MemberView struct {
	UserID     string `json:"userId"`
	Username   string `json:"username"`
	UserStatus string `json:"userStatus"`
	Role       string `json:"role"`
	Inherited  bool   `json:"inherited"`
}

type MemberPage struct {
	Items      []MemberView `json:"items"`
	NextCursor string       `json:"nextCursor,omitempty"`
}
