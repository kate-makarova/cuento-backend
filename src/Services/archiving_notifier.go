package Services

import (
	"context"
	"cuento-backend/src/Entities"
	"cuento-backend/src/Events"
	"cuento-backend/src/Logging"
	"database/sql"
	"time"
)

func runAbsenceStartedNotifications(db *sql.DB) {
	rows, err := db.Query(`
		SELECT au.id, au.user_id, au.absence_end_date
		FROM absent_users au
		WHERE DATE(au.absence_start_date) = CURDATE()
		  AND au.is_deleted = 0
		  AND au.start_notified = 0`,
	)
	if err != nil {
		Logging.Errorf(InstanceOf(db), "Absence started notifications: failed to query: %v", err)
		return
	}
	defer rows.Close()

	type absenceRow struct {
		id             int
		userID         int
		absenceEndDate time.Time
	}
	var absences []absenceRow
	for rows.Next() {
		var a absenceRow
		if rows.Scan(&a.id, &a.userID, &a.absenceEndDate) == nil {
			absences = append(absences, a)
		}
	}

	for _, a := range absences {
		if _, err := db.Exec("UPDATE absent_users SET start_notified = 1 WHERE id = ?", a.id); err != nil {
			Logging.Errorf(InstanceOf(db), "Absence started notifications: failed to mark notified for absence %d: %v", a.id, err)
			continue
		}
		Events.Publish(db, Events.UserAbsenceStarted, Events.UserAbsenceStartedEvent{
			UserID:         a.userID,
			AbsenceEndDate: a.absenceEndDate,
		})
	}
}

var archivingWarningThresholds = []int{10, 5, 3, 2, 1}

// absenceRecalculationLookbackDays covers absences that ended while daily runs were missed;
// recalculating an already-correct timer is harmless.
const absenceRecalculationLookbackDays = 7

// StartArchivingNotifier runs the daily jobs once at startup, so a restart catches up on a
// missed run, and then every day at 09:00 UTC. Every job is safe to repeat on the same day.
func StartArchivingNotifier(db *sql.DB) {
	SiteFor(db).Go(func(ctx context.Context) {
		RunDailyArchivingJobs(db)

		now := time.Now().UTC()
		next := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, time.UTC)
		if !next.After(now) {
			next = next.Add(24 * time.Hour)
		}

		if !sleepCtx(ctx, time.Until(next)) {
			return
		}
		RunDailyArchivingJobs(db)
		runEvery(ctx, 24*time.Hour, func() { RunDailyArchivingJobs(db) })
	})
}

// RunDailyArchivingJobs recalculates absence credit before anything reads it, then archives,
// warns, and announces absences that start today.
func RunDailyArchivingJobs(db *sql.DB) {
	started := time.Now()
	Logging.Infof(InstanceOf(db), "Daily archiving jobs: started")
	runAbsenceExpirationRecalculations(db)
	runAutoArchiving(db)
	runArchivingNotifications(db)
	runAbsenceStartedNotifications(db)
	Logging.Infof(InstanceOf(db), "Daily archiving jobs: finished in %s", time.Since(started).Round(time.Millisecond))
}

func runAbsenceExpirationRecalculations(db *sql.DB) {
	rows, err := db.Query(`
		SELECT DISTINCT user_id FROM absent_users
		WHERE is_deleted = 0
		  AND absence_end_date < NOW()
		  AND absence_end_date >= NOW() - INTERVAL ? DAY
	`, absenceRecalculationLookbackDays)
	if err != nil {
		Logging.Errorf(InstanceOf(db), "Absence expiration recalculations: failed to query: %v", err)
		return
	}
	defer rows.Close()

	var userIDs []int
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			userIDs = append(userIDs, id)
		}
	}

	for _, userID := range userIDs {
		RecalculateAbsenceTimerStartForUser(userID, db)
	}
	Logging.Infof(InstanceOf(db), "Absence expiration recalculations: %d user(s) recalculated", len(userIDs))
}

func runAutoArchiving(db *sql.DB) {
	if !GetAutoArchivingEnabled(db) {
		return
	}

	autoArchivingDays := GetAutoArchivingDays(db)

	rows, err := db.Query(`
		SELECT cb.id, cb.name, cb.user_id
		FROM character_base cb
		JOIN users u ON u.id = cb.user_id
		JOIN absence_timer_start ats ON ats.character_id = cb.id
		LEFT JOIN absent_users au ON au.user_id = cb.user_id
			AND au.absence_start_date <= NOW() AND au.absence_end_date >= NOW() AND au.is_deleted = 0
		LEFT JOIN auto_archiving_immunity aai ON aai.character_id = cb.id
			AND aai.start_date <= NOW() AND aai.end_date >= NOW()
		WHERE cb.character_status = ?
		AND u.user_status = ?
		AND DATEDIFF(NOW(), ats.start_date) - ats.extra_days >= ?
		AND au.id IS NULL
		AND aai.id IS NULL
	`, Entities.ActiveCharacter, Entities.ActiveUser, autoArchivingDays)
	if err != nil {
		Logging.Errorf(InstanceOf(db), "Auto archiving: failed to query characters: %v", err)
		return
	}

	type charRow struct {
		id     int
		name   string
		userID int
	}

	var chars []charRow
	for rows.Next() {
		var ch charRow
		if err := rows.Scan(&ch.id, &ch.name, &ch.userID); err != nil {
			continue
		}
		chars = append(chars, ch)
	}
	rows.Close()

	archived := 0
	defer func() {
		Logging.Infof(InstanceOf(db), "Auto archiving: archived %d of %d due character(s)", archived, len(chars))
	}()
	for _, ch := range chars {
		tx, err := db.Begin()
		if err != nil {
			Logging.Errorf(InstanceOf(db), "Auto archiving: failed to begin transaction for character %d: %v", ch.id, err)
			continue
		}

		res, found, err := DeactivateCharacterInTx(tx, db, ch.id)
		if err != nil {
			Logging.Errorf(InstanceOf(db), "Auto archiving: failed to deactivate character %d: %v", ch.id, err)
			tx.Rollback()
			continue
		}
		if !found {
			tx.Rollback()
			continue
		}

		if err := tx.Commit(); err != nil {
			Logging.Errorf(InstanceOf(db), "Auto archiving: failed to commit for character %d: %v", ch.id, err)
			continue
		}

		archived++
		PublishCharacterDeactivatedEvents(db, res)

		lang := GetUserLanguage(ch.userID, db)
		localizer := NewLocalizer(db, lang)
		Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
			UserID: ch.userID,
			Type:   "auto_archiving",
			Message: TData(localizer, "auto_archiving.deactivated", map[string]interface{}{
				"Name": ch.name,
			}),
			Data: map[string]interface{}{
				"character_id":   ch.id,
				"character_name": ch.name,
			},
		})
	}
}

func runArchivingNotifications(db *sql.DB) {
	if !GetAutoArchivingEnabled(db) {
		return
	}

	autoArchivingDays := GetAutoArchivingDays(db)

	// Warn immune characters whose protection expires at a threshold day and will be immediately archived.
	for _, threshold := range archivingWarningThresholds {
		rows, err := db.Query(`
			SELECT
				cb.id,
				cb.name,
				cb.user_id,
				DATE(aai_exp.end_date) AS base_date
			FROM character_base cb
			JOIN users u ON u.id = cb.user_id
			JOIN absence_timer_start ats ON ats.character_id = cb.id
			JOIN (
				SELECT character_id, MAX(end_date) AS end_date
				FROM auto_archiving_immunity
				WHERE end_date >= NOW()
				GROUP BY character_id
			) aai_exp ON aai_exp.character_id = cb.id
			LEFT JOIN absent_users au ON au.user_id = cb.user_id
				AND au.absence_start_date <= NOW() AND au.absence_end_date >= NOW() AND au.is_deleted = 0
			WHERE cb.character_status = ?
			AND u.user_status = ?
			AND DATEDIFF(aai_exp.end_date, NOW()) = ?
			AND ? - (DATEDIFF(aai_exp.end_date, ats.start_date) - ats.extra_days) <= 0
			AND au.id IS NULL
		`, Entities.ActiveCharacter, Entities.ActiveUser, threshold, autoArchivingDays)
		if err != nil {
			Logging.Errorf(InstanceOf(db), "Archiving notifier (immunity expiry): failed to query for threshold %d: %v", threshold, err)
			continue
		}

		type charRow struct {
			id       int
			name     string
			userID   int
			baseDate time.Time
		}

		var chars []charRow
		for rows.Next() {
			var ch charRow
			if err := rows.Scan(&ch.id, &ch.name, &ch.userID, &ch.baseDate); err != nil {
				continue
			}
			chars = append(chars, ch)
		}
		rows.Close()

		for _, ch := range chars {
			var count int
			if err := db.QueryRow(
				"SELECT COUNT(*) FROM archiving_warning_log WHERE character_id = ? AND days_warning = ? AND base_date = ?",
				ch.id, threshold, ch.baseDate,
			).Scan(&count); err != nil || count > 0 {
				continue
			}

			lang := GetUserLanguage(ch.userID, db)
			localizer := NewLocalizer(db, lang)
			Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
				UserID: ch.userID,
				Type:   "auto_archiving",
				Message: TPlural(localizer, "auto_archiving.immunity_expiry_warning", threshold, map[string]interface{}{
					"Name":  ch.name,
					"Count": threshold,
				}),
				Data: map[string]interface{}{
					"character_id":   ch.id,
					"character_name": ch.name,
					"days_left":      threshold,
				},
			})

			if _, err := db.Exec(
				"INSERT INTO archiving_warning_log (character_id, days_warning, base_date) VALUES (?, ?, ?)",
				ch.id, threshold, ch.baseDate,
			); err != nil {
				Logging.Errorf(InstanceOf(db), "Archiving notifier (immunity expiry): failed to log notification for character %d: %v", ch.id, err)
			}
		}
	}

	for _, threshold := range archivingWarningThresholds {
		rows, err := db.Query(`
			SELECT
				cb.id,
				cb.name,
				cb.user_id,
				ats.start_date AS base_date
			FROM character_base cb
			JOIN users u ON u.id = cb.user_id
			JOIN absence_timer_start ats ON ats.character_id = cb.id
			LEFT JOIN absent_users au ON au.user_id = cb.user_id
				AND au.absence_start_date <= NOW() AND au.absence_end_date >= NOW() AND au.is_deleted = 0
			LEFT JOIN auto_archiving_immunity aai ON aai.character_id = cb.id
				AND aai.end_date >= NOW()
				AND aai.start_date <= DATE_ADD(ats.start_date, INTERVAL ? + ats.extra_days DAY)
			WHERE cb.character_status = ?
			AND u.user_status = ?
			AND ? - (DATEDIFF(NOW(), ats.start_date) - ats.extra_days) = ?
			AND au.id IS NULL
			AND aai.id IS NULL
		`, autoArchivingDays, Entities.ActiveCharacter, Entities.ActiveUser, autoArchivingDays, threshold)
		if err != nil {
			Logging.Errorf(InstanceOf(db), "Archiving notifier: failed to query characters for threshold %d: %v", threshold, err)
			continue
		}

		type charRow struct {
			id       int
			name     string
			userID   int
			baseDate time.Time
		}

		var chars []charRow
		for rows.Next() {
			var ch charRow
			if err := rows.Scan(&ch.id, &ch.name, &ch.userID, &ch.baseDate); err != nil {
				continue
			}
			chars = append(chars, ch)
		}
		rows.Close()

		for _, ch := range chars {
			var count int
			if err := db.QueryRow(
				"SELECT COUNT(*) FROM archiving_warning_log WHERE character_id = ? AND days_warning = ? AND base_date = ?",
				ch.id, threshold, ch.baseDate,
			).Scan(&count); err != nil || count > 0 {
				continue
			}

			lang := GetUserLanguage(ch.userID, db)
			localizer := NewLocalizer(db, lang)
			Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
				UserID: ch.userID,
				Type:   "auto_archiving",
				Message: TPlural(localizer, "auto_archiving.archiving_warning", threshold, map[string]interface{}{
					"Name":  ch.name,
					"Count": threshold,
				}),
				Data: map[string]interface{}{
					"character_id":   ch.id,
					"character_name": ch.name,
					"days_left":      threshold,
				},
			})

			if _, err := db.Exec(
				"INSERT INTO archiving_warning_log (character_id, days_warning, base_date) VALUES (?, ?, ?)",
				ch.id, threshold, ch.baseDate,
			); err != nil {
				Logging.Errorf(InstanceOf(db), "Archiving notifier: failed to log notification for character %d: %v", ch.id, err)
			}
		}
	}
}
