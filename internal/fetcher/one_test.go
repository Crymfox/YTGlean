package fetcher

import (
	"context"
	"errors"
	"testing"

	"github.com/CrymfoxLabs/YTGlean/internal/video"
)

// metaFor returns a canned metadata resolver for the given videos.
func metaFor(videos map[string]*video.Metadata) func(context.Context, string) (*video.Metadata, error) {
	return func(ctx context.Context, videoID string) (*video.Metadata, error) {
		m, ok := videos[videoID]
		if !ok {
			return nil, errors.New("no metadata for " + videoID)
		}
		return m, nil
	}
}

func TestFetchOneStoresAndSuggestsUntrackedChannel(t *testing.T) {
	f, store, provider := newTestFetcher(t, map[string]error{"vid11111111": nil}, nil)
	f.resolveMeta = metaFor(map[string]*video.Metadata{
		"vid11111111": {
			VideoID:     "vid11111111",
			Title:       "Some Video",
			ChannelID:   "UC111111111111111111111", // 24 chars total (UC + 22)
			ChannelName: "Some Channel",
		},
	})
	ctx := context.Background()

	res, err := f.FetchOne(ctx, "https://youtu.be/vid11111111")
	if err != nil {
		t.Fatalf("FetchOne: %v", err)
	}

	if res.VideoID != "vid11111111" {
		t.Errorf("VideoID = %q", res.VideoID)
	}
	if res.Title != "Some Video" {
		t.Errorf("Title = %q", res.Title)
	}
	if res.ChannelID != "UC111111111111111111111" {
		t.Errorf("ChannelID = %q", res.ChannelID)
	}
	if res.ChannelTracked {
		t.Error("channel should not be tracked")
	}
	if !res.NewChannel {
		t.Error("NewChannel should be true")
	}
	if res.Transcript == nil || res.Transcript.FullText != "text for vid11111111" {
		t.Errorf("Transcript = %+v", res.Transcript)
	}

	// Channel row exists, untracked
	ch, _ := store.GetChannelByID(ctx, "UC111111111111111111111")
	if ch == nil {
		t.Fatal("channel row not created")
	}
	if ch.Tracked {
		t.Error("channel row should be untracked")
	}

	// Video + transcript stored
	if v, _ := store.GetVideo(ctx, "vid11111111"); v == nil {
		t.Fatal("video row not created")
	}
	if ok, _ := store.HasAnyTranscript(ctx, "vid11111111"); !ok {
		t.Fatal("transcript not stored")
	}

	// Tracked channel listing must not include it
	tracked, _ := store.ListTrackedChannels(ctx)
	if len(tracked) != 0 {
		t.Fatalf("untracked channel appeared in ListTrackedChannels: %+v", tracked)
	}

	if provider.calls["vid11111111"] != 1 {
		t.Errorf("provider calls = %d, want 1", provider.calls["vid11111111"])
	}
}

func TestFetchOneIdempotent(t *testing.T) {
	f, _, provider := newTestFetcher(t, map[string]error{"vid11111111": nil}, nil)
	f.resolveMeta = metaFor(map[string]*video.Metadata{
		"vid11111111": {VideoID: "vid11111111", ChannelID: "UC111111111111111111111", ChannelName: "Some Channel", Title: "T"},
	})
	ctx := context.Background()

	if _, err := f.FetchOne(ctx, "vid11111111"); err != nil {
		t.Fatalf("first FetchOne: %v", err)
	}
	res, err := f.FetchOne(ctx, "https://www.youtube.com/watch?v=vid11111111")
	if err != nil {
		t.Fatalf("second FetchOne: %v", err)
	}
	if !res.AlreadyStored {
		t.Error("second call should report AlreadyStored")
	}
	if res.Transcript == nil {
		t.Error("stored transcript should be returned")
	}
	if provider.calls["vid11111111"] != 1 {
		t.Errorf("provider calls = %d, want 1 (no refetch)", provider.calls["vid11111111"])
	}
}

func TestFetchOneTrackedChannel(t *testing.T) {
	f, store, _ := newTestFetcher(t, map[string]error{"vid11111111": nil}, nil)
	f.resolveMeta = metaFor(map[string]*video.Metadata{
		"vid11111111": {VideoID: "vid11111111", ChannelID: "UC111111111111111111111", ChannelName: "Meta Name", Title: "T"},
	})
	ctx := context.Background()

	// Channel already tracked with a user-set name
	if err := store.AddChannel(ctx, "UC111111111111111111111", "User Name", "url"); err != nil {
		t.Fatalf("AddChannel: %v", err)
	}

	res, err := f.FetchOne(ctx, "vid11111111")
	if err != nil {
		t.Fatalf("FetchOne: %v", err)
	}
	if !res.ChannelTracked {
		t.Error("channel should be reported tracked")
	}
	if res.NewChannel {
		t.Error("NewChannel should be false")
	}
	if res.ChannelName != "User Name" {
		t.Errorf("ChannelName = %q, want stored name %q", res.ChannelName, "User Name")
	}
}

func TestFetchOneMetadataFailure(t *testing.T) {
	f, _, _ := newTestFetcher(t, nil, nil)
	f.resolveMeta = func(ctx context.Context, videoID string) (*video.Metadata, error) {
		return nil, errors.New("video unavailable")
	}

	if _, err := f.FetchOne(context.Background(), "vid11111111"); err == nil {
		t.Fatal("expected error on metadata failure")
	}
}

func TestFetchOneTranscriptFailureStillStoresVideo(t *testing.T) {
	f, store, _ := newTestFetcher(t, map[string]error{"vid11111111": errors.New("no transcript found for video")}, nil)
	f.resolveMeta = metaFor(map[string]*video.Metadata{
		"vid11111111": {VideoID: "vid11111111", ChannelID: "UC111111111111111111111", ChannelName: "Some Channel", Title: "T"},
	})
	ctx := context.Background()

	_, err := f.FetchOne(ctx, "vid11111111")
	if err == nil {
		t.Fatal("expected error when transcript fetch fails")
	}

	// Video row and channel row should still exist
	if v, _ := store.GetVideo(ctx, "vid11111111"); v == nil {
		t.Fatal("video row should be stored even without a transcript")
	}
	if ch, _ := store.GetChannelByID(ctx, "UC111111111111111111111"); ch == nil {
		t.Fatal("channel row should be ensured")
	}
}

func TestFetchOneBadInput(t *testing.T) {
	f, _, _ := newTestFetcher(t, nil, nil)
	for _, input := range []string{"", "not-a-url-or-id", "https://example.com/watch?v=x"} {
		if _, err := f.FetchOne(context.Background(), input); err == nil {
			t.Fatalf("FetchOne(%q) should fail", input)
		}
	}
}
