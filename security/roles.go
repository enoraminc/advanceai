package security

// Role is the permission level of the caller an agent acts for. The host maps
// its own identities onto these; this package does no authentication.
type Role string

const (
	RoleAdmin  Role = "admin"
	RoleUser   Role = "user"
	RoleViewer Role = "viewer"
)
