package imapx

import "mail-tools/internal/lang"

// Access is what a connection may change on the server. Without anything it only reads, so a caller that forgets to ask can do no harm. Which account may
// be moved in is decided by its method (accounts.SortServer) where the connection is made, and which one is deleted in by its deletion period
// (accounts.Backup.ServerMonths), with any method: sorter.ConnectToSort is the only one that asks for Move, the last step of the full match
// (backup/clear.go) the only one for Delete, and another version of a draft (drafts/change.go) for PutAway.
type Access uint8

const (
	// Add: creating folders and putting mails into them. That is what restoring, copying to another account and the draft of an agent need.
	Add Access = 1 << iota
	// Move: moving mails and marking them as read
	Move
	// Delete: deleting mails
	Delete
	// PutAway: moving a former version of a draft that Mail-Tools has written from the drafts folder into the trash, once another one is in its place
	// (drafts/change.go). As with Add, any method allows it.
	PutAway
)

// DeniedError: the connection was not made for this. Nothing was sent to the server.
type DeniedError struct{ Need Access }

func (e *DeniedError) Error() string {
	return lang.T("Diese Verbindung darf auf dem Server nichts ändern.")
}

// May says no with a DeniedError unless the connection was made for all of this. Everything that changes the server asks here first. Moves and deletions
// are also stopped by Select, which opens no folder for writing without one of these: from a folder opened with EXAMINE no server moves or deletes anything.
func (c *Conn) May(need Access) error {
	if c.access&need != need {
		return &DeniedError{need}
	}
	return nil
}
