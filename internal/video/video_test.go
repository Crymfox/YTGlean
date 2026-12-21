package video

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestParseVideoURL(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{"bare ID", "dQw4w9WgXcQ", "dQw4w9WgXcQ", false},
		{"watch URL", "https://www.youtube.com/watch?v=dQw4w9WgXcQ", "dQw4w9WgXcQ", false},
		{"watch URL with params", "https://www.youtube.com/watch?v=dQw4w9WgXcQ&t=30s", "dQw4w9WgXcQ", false},
		{"m.youtube watch", "https://m.youtube.com/watch?v=dQw4w9WgXcQ", "dQw4w9WgXcQ", false},
		{"music.youtube watch", "https://music.youtube.com/watch?v=dQw4w9WgXcQ", "dQw4w9WgXcQ", false},
		{"youtu.be", "https://youtu.be/dQw4w9WgXcQ", "dQw4w9WgXcQ", false},
		{"youtu.be with timestamp", "https://youtu.be/dQw4w9WgXcQ?t=42", "dQw4w9WgXcQ", false},
		{"shorts", "https://www.youtube.com/shorts/dQw4w9WgXcQ", "dQw4w9WgXcQ", false},
		{"live", "https://www.youtube.com/live/dQw4w9WgXcQ", "dQw4w9WgXcQ", false},
		{"embed", "https://www.youtube.com/embed/dQw4w9WgXcQ", "dQw4w9WgXcQ", false},
		{"nocookie embed", "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ", "dQw4w9WgXcQ", false},
		{"v path", "https://www.youtube.com/v/dQw4w9WgXcQ", "dQw4w9WgXcQ", false},
		{"bare ID padded", "  dQw4w9WgXcQ  ", "dQw4w9WgXcQ", false},
		{"channel URL rejected", "https://www.youtube.com/@Fireship", "", true},
		{"non-youtube host rejected", "https://example.com/watch?v=dQw4w9WgXcQ", "", true},
		{"too short ID", "abc123", "", true},
		{"empty", "", "", true},
		{"watch without v param", "https://www.youtube.com/watch", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseVideoURL(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParseVideoURL(%q) = %q, want error", tt.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseVideoURL(%q): %v", tt.input, err)
			}
			if got != tt.want {
				t.Fatalf("ParseVideoURL(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestResolveMetadata(t *testing.T) {
	published := "2024-05-01"
	html := `<!DOCTYPE html><html><script>
	var ytInitialPlayerResponse = {
		"videoDetails": {
			"videoId": "dQw4w9WgXcQ",
			"title": "Rick Astley - Never Gonna Give You Up",
			"channelId": "UCuAXFkgcl1NNWza3KMXof5g",
			"author": "Rick Astley",
			"lengthSeconds": "213"
		},
		"microformat": {
			"playerMicroformatRenderer": {
				"publishDate": "` + published + `"
			}
		}
	};
	</script></html>`

	orig := fetchPage
	fetchPage = func(ctx context.Context, url string) (string, error) { return html, nil }
	t.Cleanup(func() { fetchPage = orig })

	meta, err := ResolveMetadata(context.Background(), "dQw4w9WgXcQ")
	if err != nil {
		t.Fatalf("ResolveMetadata: %v", err)
	}
	if meta.VideoID != "dQw4w9WgXcQ" {
		t.Errorf("VideoID = %q", meta.VideoID)
	}
	if meta.Title != "Rick Astley - Never Gonna Give You Up" {
		t.Errorf("Title = %q", meta.Title)
	}
	if meta.ChannelID != "UCuAXFkgcl1NNWza3KMXof5g" {
		t.Errorf("ChannelID = %q", meta.ChannelID)
	}
	if meta.ChannelName != "Rick Astley" {
		t.Errorf("ChannelName = %q", meta.ChannelName)
	}
	if meta.Duration == nil || *meta.Duration != 213 {
		t.Errorf("Duration = %v, want 213", meta.Duration)
	}
	if meta.PublishedAt == nil || meta.PublishedAt.Format("2006-01-02") != published {
		t.Errorf("PublishedAt = %v, want %s", meta.PublishedAt, published)
	}
}

func TestResolveMetadataRegexFallback(t *testing.T) {
	html := `<html><head><title>Some Video - YouTube</title></head><body>
	<script>"channelId":"UCuAXFkgcl1NNWza3KMXof5g","author":"Some Channel"</script>
	</body></html>`

	orig := fetchPage
	fetchPage = func(ctx context.Context, url string) (string, error) { return html, nil }
	t.Cleanup(func() { fetchPage = orig })

	meta, err := ResolveMetadata(context.Background(), "dQw4w9WgXcQ")
	if err != nil {
		t.Fatalf("ResolveMetadata: %v", err)
	}
	if meta.ChannelID != "UCuAXFkgcl1NNWza3KMXof5g" {
		t.Errorf("ChannelID = %q", meta.ChannelID)
	}
	if meta.ChannelName != "Some Channel" {
		t.Errorf("ChannelName = %q", meta.ChannelName)
	}
}

func TestResolveMetadataUnavailableVideo(t *testing.T) {
	orig := fetchPage
	fetchPage = func(ctx context.Context, url string) (string, error) {
		return "", errors.New("boom")
	}
	t.Cleanup(func() { fetchPage = orig })

	if _, err := ResolveMetadata(context.Background(), "dQw4w9WgXcQ"); err == nil {
		t.Fatal("expected error when page fetch fails")
	}

	fetchPage = func(ctx context.Context, url string) (string, error) {
		return "<html><body>nothing useful</body></html>", nil
	}
	if _, err := ResolveMetadata(context.Background(), "dQw4w9WgXcQ"); err == nil {
		t.Fatal("expected error when channel ID cannot be extracted")
	}
}

func TestParseVideoURLPerformanceSanity(t *testing.T) {
	if _, err := ParseVideoURL(time.Now().Format("150405")); err == nil {
		t.Fatal("6-digit string should not parse as a video ID")
	}
}
