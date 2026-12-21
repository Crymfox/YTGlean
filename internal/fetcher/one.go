package fetcher

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/CrymfoxLabs/YTGlean/internal/transcript"
	"github.com/CrymfoxLabs/YTGlean/internal/video"
)

// OneResult reports the outcome of a single-video fetch.
type OneResult struct {
	VideoID        string
	Title          string
	ChannelID      string
	ChannelName    string
	ChannelTracked bool
	NewChannel     bool // channel row was created by this fetch (untracked)
	AlreadyStored  bool // transcript was already in the database
	Transcript     *transcript.Transcript
}

// channelURLFor returns the canonical channel URL for a channel ID.
func channelURLFor(channelID string) string {
	return "https://www.youtube.com/channel/" + channelID
}

// FetchOne fetches and stores the transcript of a single arbitrary YouTube
// video, given a URL or bare video ID. Unlike the queue-backed pipeline, the
// result is available immediately: metadata is resolved, the (possibly
// untracked) channel row is ensured, the video recorded, and the transcript
// fetched through the configured provider with language fallback and rate
// limiting. Re-running on an already-stored video returns the stored
// transcript.
func (f *Fetcher) FetchOne(ctx context.Context, input string) (*OneResult, error) {
	videoID, err := video.ParseVideoURL(input)
	if err != nil {
		return nil, err
	}

	// Idempotent: return the stored transcript if we already have one.
	if ok, err := f.store.HasAnyTranscript(ctx, videoID); err == nil && ok {
		return f.storedResult(ctx, videoID)
	}

	meta, err := f.resolveMeta(ctx, videoID)
	if err != nil {
		return nil, fmt.Errorf("resolving video %s: %w", videoID, err)
	}

	res := &OneResult{
		VideoID:     videoID,
		Title:       meta.Title,
		ChannelID:   meta.ChannelID,
		ChannelName: meta.ChannelName,
	}

	ch, err := f.store.GetChannelByID(ctx, meta.ChannelID)
	if err != nil {
		return nil, err
	}
	switch {
	case ch == nil:
		res.NewChannel = true
		if err := f.store.EnsureChannel(ctx, meta.ChannelID, meta.ChannelName, channelURLFor(meta.ChannelID)); err != nil {
			return nil, err
		}
	default:
		res.ChannelTracked = ch.Tracked
		if ch.Name != "" {
			res.ChannelName = ch.Name
		}
	}

	// Record the video even if the transcript fetch fails later; the row is
	// inserted idempotently.
	if err := f.store.AddVideo(ctx, videoID, meta.ChannelID, meta.Title, meta.PublishedAt); err != nil {
		return nil, err
	}

	if err := f.limiter.WaitProvider(ctx, f.provider.Name()); err != nil {
		return nil, err
	}

	slog.Info("fetching transcript for single video", "video", videoID, "title", meta.Title)

	tx, err := f.provider.FetchTranscript(ctx, videoID, f.cfg.Languages)
	if err != nil {
		return nil, fmt.Errorf("fetching transcript for %s: %w", videoID, err)
	}

	if err := f.store.AddTranscript(ctx, tx.VideoID, tx.Language, tx.RawJSON, tx.FullText, tx.Provider); err != nil {
		return nil, err
	}

	slog.Info("transcript stored", "video", videoID, "provider", tx.Provider,
		"segments", len(tx.Segments), "chars", len(tx.FullText))

	res.Transcript = tx
	return res, nil
}

// storedResult builds a OneResult for a video whose transcript is already in
// the database.
func (f *Fetcher) storedResult(ctx context.Context, videoID string) (*OneResult, error) {
	res := &OneResult{VideoID: videoID, AlreadyStored: true}

	if v, err := f.store.GetVideo(ctx, videoID); err != nil {
		return nil, err
	} else if v != nil {
		res.Title = v.Title
		res.ChannelID = v.ChannelID
	}

	if res.ChannelID != "" {
		if ch, err := f.store.GetChannelByID(ctx, res.ChannelID); err != nil {
			return nil, err
		} else if ch != nil {
			res.ChannelName = ch.Name
			res.ChannelTracked = ch.Tracked
		}
	}

	t, err := f.store.GetTranscriptAnyLanguage(ctx, videoID)
	if err != nil {
		return nil, err
	}
	if t != nil {
		tx := &transcript.Transcript{
			VideoID:  t.VideoID,
			Language: t.Language,
			FullText: derefString(t.ContentText),
			RawJSON:  derefString(t.ContentJSON),
			Provider: t.Provider,
		}
		res.Transcript = tx
	}

	return res, nil
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
