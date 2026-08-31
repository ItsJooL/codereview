package state

// SessionStore abstracts session persistence for testability.
type SessionStore interface {
	LoadSession() (*ReviewSession, error)
	SaveSession(session *ReviewSession) error
	HasPreviousSession() bool
	LoadAndModify(fn func(*ReviewSession) error) error
	ClearDraft() error
}
