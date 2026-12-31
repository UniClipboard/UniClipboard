package store

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"hash/maphash"
	"time"
)

const ImageWindow = 3 * time.Second

// ImageDecision is transient. Only a successful commit may report a join.
// The tag is scoped to this process and never derived from clipboard bytes.
type ImageDecision struct {
	FirstMs int64
	Members int64
	Tag     uint32
}

var imageLogSeed = maphash.MakeSeed()

func imageSource(it *HistoryItem) string {
	switch it.OriginKind {
	case "local_system", "explicit":
		return "local"
	case "apple_handoff":
		return "apple_handoff"
	case "remote_device":
		return "device:" + it.DeviceID
	case "external":
		if it.ImageChannel != "" {
			return "channel:" + it.ImageChannel
		}
		return "plugin:" + it.PluginID
	}
	return ""
}

// groupImage runs inside publication. The first arrival fixes the window
// for every member, including after the first member is deleted. Neither
// exact repeats nor a chain of different transports may extend it.
func groupImage(tx *sql.Tx, seq int64, it *HistoryItem) error {
	source := imageSource(it)
	if source == "" {
		return nil
	}
	now := max(it.CreatedMs, it.LastSeenMs)
	cutoff := now - ImageWindow.Milliseconds()
	if it.Seq != 0 {
		var first int64
		var prior string
		err := tx.QueryRow("SELECT first_ms,source FROM history_images WHERE item_seq=?", seq).Scan(&first, &prior)
		if err == nil && first > cutoff && first <= now {
			if it.ImageDecision != nil {
				it.ImageDecision.FirstMs = first
			}
			if prior != source {
				// Exact reuse updates the displayed source. A conflict must
				// expose both originals without extending the group's window.
				_, err = tx.Exec(`UPDATE history_images SET source=?,
                    group_id=CASE WHEN EXISTS (
                        SELECT 1 FROM history_images other
                        WHERE other.group_id=history_images.group_id AND other.source=?
                    ) THEN NULL ELSE group_id END WHERE item_seq=?`, source, source, seq)
				return err
			}
			return nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	var anchor, first int64
	var group sql.NullString
	const selectGroup = `SELECT g.item_seq,g.first_ms,g.group_id`
	// Only an existing multi-member group needs an indexed count. The
	// common first pair is known without counting. No extra statement.
	const withCount = selectGroup + `,CASE WHEN g.group_id IS NULL THEN 1 ELSE
        (SELECT COUNT(*) FROM history_images m WHERE m.group_id=g.group_id) END`
	const candidates = ` FROM history_images g JOIN clip_items c ON c.seq=g.item_seq
        WHERE g.width=? AND g.height=? AND g.bytes=? AND g.first_ms>? AND g.first_ms<=?
          AND g.item_seq<>? AND g.source<>? AND (c.expires_ms=0 OR c.expires_ms>?)
          AND NOT EXISTS (SELECT 1 FROM history_images other WHERE other.group_id=g.group_id AND other.source=?)
        ORDER BY g.first_ms DESC,g.item_seq DESC LIMIT 1`
	query := selectGroup + candidates
	var members int64
	if it.ImageDecision != nil {
		query = withCount + candidates
	}
	row := tx.QueryRow(query, it.ImageWidth, it.ImageHeight, it.TotalBytes, cutoff, now, seq, source, now, source)
	var err error
	if it.ImageDecision == nil {
		err = row.Scan(&anchor, &first, &group)
	} else {
		err = row.Scan(&anchor, &first, &group, &members)
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		first = now
	case err != nil:
		return err
	case !group.Valid:
		group = sql.NullString{String: rand.Text(), Valid: true}
		if _, err = tx.Exec("UPDATE history_images SET group_id=? WHERE item_seq=?", group, anchor); err != nil {
			return err
		}
	}
	if d := it.ImageDecision; d != nil {
		d.FirstMs = first
		if group.Valid {
			d.Tag = uint32(maphash.String(imageLogSeed, group.String))
			d.Members = members + 1
		}
	}
	_, err = tx.Exec(`INSERT OR REPLACE INTO history_images(item_seq,width,height,bytes,first_ms,source,group_id)
        VALUES(?,?,?,?,?,?,?)`, seq, it.ImageWidth, it.ImageHeight, it.TotalBytes, first, source, group)
	return err
}
