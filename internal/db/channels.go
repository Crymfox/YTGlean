package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type Channel struct {
	ID          int64      `json:"id"`
	ChannelID   string     `json:"channel_id"`
	Name        string     `json:"name"`
	URL         string     `json:"url"`
	AddedAt     time.Time  `json:"added_at"`
	LastChecked *time.Time `json:"last_checked,omitempty"`
	Tracked     bool       `json:"tracked"`
}

const channelColumns = "id, channel_id, name, url, added_at, last_checked, tracked"

// AddChannel adds a channel as tracked, or adopts an existing untracked
// channel row (e.g. one created by an ad-hoc video fetch) by flipping
// tracked to 1.
func (s *Store) AddChannel(ctx context.Context, channelID, name, url string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO channels (channel_id, name, url, tracked) VALUES (?, ?, ?, 1)
		 ON CONFLICT(channel_id) DO UPDATE SET name = excluded.name, url = excluded.url, tracked = 1`,
		channelID, name, url,
	)
	if err != nil {
		return fmt.Errorf("adding channel %s: %w", channelID, err)
	}
	return nil
}

// EnsureChannel records a channel row without tracking it. Used when storing
// videos from channels the user does not follow: the row satisfies the videos
// foreign key but is excluded from feed polling. An existing row is never
// downgraded to untracked, and a tracked channel's name/URL are never
// overwritten by auto-resolved values.
func (s *Store) EnsureChannel(ctx context.Context, channelID, name, url string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO channels (channel_id, name, url, tracked) VALUES (?, ?, ?, 0)
		 ON CONFLICT(channel_id) DO UPDATE SET
		   name = CASE WHEN channels.tracked = 0 AND excluded.name != '' THEN excluded.name ELSE channels.name END,
		   url  = CASE WHEN channels.tracked = 0 AND excluded.url  != '' THEN excluded.url  ELSE channels.url  END`,
		channelID, name, url,
	)
	if err != nil {
		return fmt.Errorf("ensuring channel %s: %w", channelID, err)
	}
	return nil
}

func (s *Store) RemoveChannel(ctx context.Context, channelID string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM channels WHERE channel_id = ?", channelID)
	if err != nil {
		return fmt.Errorf("removing channel %s: %w", channelID, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("channel %s not found", channelID)
	}
	return nil
}

// ListChannels returns all channel rows, tracked and untracked.
func (s *Store) ListChannels(ctx context.Context) ([]Channel, error) {
	return s.listChannels(ctx, "SELECT "+channelColumns+" FROM channels ORDER BY name")
}

// ListTrackedChannels returns only channels the user follows.
func (s *Store) ListTrackedChannels(ctx context.Context) ([]Channel, error) {
	return s.listChannels(ctx, "SELECT "+channelColumns+" FROM channels WHERE tracked = 1 ORDER BY name")
}

func (s *Store) listChannels(ctx context.Context, query string) ([]Channel, error) {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("listing channels: %w", err)
	}
	defer rows.Close()

	var channels []Channel
	for rows.Next() {
		ch, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		channels = append(channels, *ch)
	}
	return channels, rows.Err()
}

func (s *Store) getChannel(ctx context.Context, query string, arg string) (*Channel, error) {
	row := s.db.QueryRowContext(ctx, query, arg)
	ch, err := scanChannel(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return ch, nil
}

func (s *Store) GetChannelByName(ctx context.Context, name string) (*Channel, error) {
	ch, err := s.getChannel(ctx,
		"SELECT "+channelColumns+" FROM channels WHERE name = ?", name)
	if err != nil {
		return nil, fmt.Errorf("getting channel by name %s: %w", name, err)
	}
	return ch, nil
}

func (s *Store) GetChannelByID(ctx context.Context, channelID string) (*Channel, error) {
	ch, err := s.getChannel(ctx,
		"SELECT "+channelColumns+" FROM channels WHERE channel_id = ?", channelID)
	if err != nil {
		return nil, fmt.Errorf("getting channel %s: %w", channelID, err)
	}
	return ch, nil
}

func (s *Store) UpdateLastChecked(ctx context.Context, channelID string) error {
	_, err := s.db.ExecContext(ctx,
		"UPDATE channels SET last_checked = datetime('now') WHERE channel_id = ?",
		channelID,
	)
	return err
}

// scanChannel scans a channel row from a single-row scanner (*sql.Row or *sql.Rows).
func scanChannel(scanner interface{ Scan(dest ...any) error }) (*Channel, error) {
	var ch Channel
	var addedAt string
	var lastChecked sql.NullString
	if err := scanner.Scan(&ch.ID, &ch.ChannelID, &ch.Name, &ch.URL, &addedAt, &lastChecked, &ch.Tracked); err != nil {
		return nil, err
	}
	ch.AddedAt, _ = time.Parse("2006-01-02 15:04:05", addedAt)
	if lastChecked.Valid {
		t, _ := time.Parse("2006-01-02 15:04:05", lastChecked.String)
		ch.LastChecked = &t
	}
	return &ch, nil
}
