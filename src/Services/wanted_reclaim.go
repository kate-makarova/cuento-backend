package Services

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"errors"
	"fmt"
)

// ErrWantedNotAvailable is returned when a character asks to re-claim a wanted
// listing that is inactive, deleted, or held or booked by someone else.
var ErrWantedNotAvailable = errors.New("wanted character is not available")

// WantedClaimLink is a character's connection to the wanted listing it was created from.
type WantedClaimLink struct {
	WantedCharacterID int
	WantedName        string
	ClaimID           int
	ClaimRecordID     int
	// Held: the listing is still claimed through this character's own claim record.
	Held bool
	// Available: the listing is active, not deleted, not claimed, and nobody else has booked it.
	Available bool
}

// Reclaimable reports whether the character lost the listing and may take it again.
func (l *WantedClaimLink) Reclaimable() bool {
	return l != nil && !l.Held && l.Available
}

// FindWantedClaimLink returns the wanted listing behind the character's latest
// wanted claim record, or nil when the character was not created from a wanted listing.
func FindWantedClaimLink(q DBExecutor, characterID int) (*WantedClaimLink, error) {
	var l WantedClaimLink
	err := q.QueryRow(`
		SELECT wcb.id, wcb.name, cr.claim_id, cr.id,
			(wcb.is_claimed = true AND cc.claim_record_id <=> cr.id),
			(wcb.is_claimed = false
				AND (wcb.is_deleted IS NULL OR wcb.is_deleted = false)
				AND wcb.wanted_character_status = 0
				AND t.status != ?
				AND NOT EXISTS (
					SELECT 1 FROM claim_record other
					WHERE other.claim_id = cr.claim_id AND other.id != cr.id
					  AND other.claim_expiration_date > NOW()
				))
		FROM claim_record cr
		JOIN character_claim cc ON cc.id = cr.claim_id
		JOIN wanted_character_base wcb ON wcb.character_claim_id = cc.id
		JOIN topics t ON t.id = wcb.topic_id
		WHERE cr.character_id = ?
		ORDER BY cr.claim_date DESC, cr.id DESC
		LIMIT 1`, Entities.DeletedTopic, characterID,
	).Scan(&l.WantedCharacterID, &l.WantedName, &l.ClaimID, &l.ClaimRecordID, &l.Held, &l.Available)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loading wanted claim link for character %d: %w", characterID, err)
	}
	return &l, nil
}

// AttachClaimRecordInTx makes the claim record the holder of its claim slot:
// closes the record's booking window and marks the claim (and its wanted listing, if any) as claimed.
func AttachClaimRecordInTx(tx *sql.Tx, claimID, claimRecordID int) error {
	if _, err := tx.Exec("UPDATE claim_record SET claim_expiration_date = NOW() WHERE id = ?", claimRecordID); err != nil {
		return fmt.Errorf("closing claim record %d: %w", claimRecordID, err)
	}
	if _, err := tx.Exec("UPDATE character_claim SET is_claimed = true, claim_record_id = ? WHERE id = ?", claimRecordID, claimID); err != nil {
		return fmt.Errorf("updating character claim %d: %w", claimID, err)
	}
	if _, err := tx.Exec("UPDATE wanted_character_base SET is_claimed = true WHERE character_claim_id = ?", claimID); err != nil {
		return fmt.Errorf("marking wanted character of claim %d as claimed: %w", claimID, err)
	}
	return nil
}

// RestoreWantedClaimInTx runs when a character becomes active: a listing the
// character still holds stays attached; a lost listing is re-claimed only when
// reclaim is set, and then it must be available (ErrWantedNotAvailable otherwise).
func RestoreWantedClaimInTx(tx *sql.Tx, link *WantedClaimLink, reclaim bool) error {
	if link.Held {
		return AttachClaimRecordInTx(tx, link.ClaimID, link.ClaimRecordID)
	}
	if !reclaim {
		return nil
	}
	if !link.Available {
		return ErrWantedNotAvailable
	}
	return AttachClaimRecordInTx(tx, link.ClaimID, link.ClaimRecordID)
}
