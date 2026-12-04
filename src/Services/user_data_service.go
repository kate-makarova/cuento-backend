package Services

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

var (
	ErrUsernameLength = errors.New("username must be 2 to 255 characters")
	ErrUsernameTaken  = errors.New("username is already taken")
	ErrUserNotFound   = errors.New("user not found")
)

// UserDataUpdate is an edit of another user's public data. Nil fields are left unchanged;
// SetSignature with a nil Signature clears it.
type UserDataUpdate struct {
	Username     *string
	Avatar       *string
	SetSignature bool
	Signature    *string
}

// UpdateUserData applies the edit. A changed username is trimmed and must be 2–255
// characters and not used by another user.
func UpdateUserData(userID int, in UserDataUpdate, db *sql.DB) error {
	var exists bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM users WHERE id = ?)", userID).Scan(&exists); err != nil {
		return fmt.Errorf("checking user %d: %w", userID, err)
	}
	if !exists {
		return ErrUserNotFound
	}

	var updates []string
	var args []interface{}
	if in.Username != nil {
		username := strings.TrimSpace(*in.Username)
		if n := utf8.RuneCountInString(username); n < 2 || n > 255 {
			return ErrUsernameLength
		}
		var taken bool
		if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM users WHERE username = ? AND id != ?)", username, userID).Scan(&taken); err != nil {
			return fmt.Errorf("checking username for user %d: %w", userID, err)
		}
		if taken {
			return ErrUsernameTaken
		}
		in.Username = &username
		updates = append(updates, "username = ?")
		args = append(args, username)
	}
	if in.Avatar != nil {
		updates = append(updates, "avatar = ?")
		args = append(args, *in.Avatar)
	}
	if in.SetSignature {
		updates = append(updates, "signature = ?")
		args = append(args, in.Signature)
	}
	if len(updates) == 0 {
		return nil
	}

	args = append(args, userID)
	if _, err := db.Exec("UPDATE users SET "+strings.Join(updates, ", ")+" WHERE id = ?", args...); err != nil {
		return fmt.Errorf("updating user %d: %w", userID, err)
	}
	if in.Username != nil {
		SiteFor(db).Activity.UpdateUsername(userID, *in.Username)
	}
	NotifyUserRefresh(userID, db)
	return nil
}
