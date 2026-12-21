// Package video resolves arbitrary YouTube videos: it parses video URLs into
// video IDs and fetches video metadata (title, channel, publish date) from the
// watch page. Used by the single-video fetch path (`ytglean video` and the
// MCP transcribe_video tool) for videos that may come from untracked channels.
package video

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// videoIDRegex matches the 11-character YouTube video ID shape.
var videoIDRegex = regexp.MustCompile(`^[\w-]{11}$`)

// Metadata describes a single video and its owning channel.
type Metadata struct {
	VideoID     string
	Title       string
	ChannelID   string
	ChannelName string
	PublishedAt *time.Time
	Duration    *int // seconds
}

// IsID reports whether input is already a bare YouTube video ID.
func IsID(input string) bool {
	return videoIDRegex.MatchString(input)
}

// ParseVideoURL extracts a video ID from a YouTube URL or accepts a bare
// 11-character video ID. Supported forms:
//
//	https://www.youtube.com/watch?v=<id>
//	https://youtu.be/<id>
//	https://www.youtube.com/shorts/<id>
//	https://www.youtube.com/live/<id>
//	https://www.youtube.com/embed/<id>
//	https://www.youtube.com/v/<id>
//	https://music.youtube.com/watch?v=<id>
//	https://www.youtube-nocookie.com/embed/<id>
func ParseVideoURL(input string) (string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", fmt.Errorf("empty video URL or ID")
	}

	if IsID(input) {
		return input, nil
	}

	u, err := url.Parse(input)
	if err != nil {
		return "", fmt.Errorf("parsing video URL %q: %w", input, err)
	}

	host := strings.ToLower(u.Hostname())
	host = strings.TrimPrefix(host, "www.")
	host = strings.TrimPrefix(host, "m.")

	var id string
	switch host {
	case "youtu.be":
		id = strings.TrimPrefix(u.Path, "/")
	case "youtube.com", "music.youtube.com", "youtube-nocookie.com":
		if v := u.Query().Get("v"); v != "" {
			id = v
		} else {
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(parts) > 0 {
				switch parts[0] {
				case "shorts", "live", "embed", "v":
					if len(parts) > 1 {
						id = parts[1]
					}
				}
			}
		}
	default:
		return "", fmt.Errorf("not a YouTube URL: %q", input)
	}

	// Strip any trailing path or query junk (e.g. ?t=30s, /path/after/id).
	if i := strings.IndexAny(id, "/?#&"); i >= 0 {
		id = id[:i]
	}

	if !IsID(id) {
		return "", fmt.Errorf("could not extract a video ID from %q", input)
	}
	return id, nil
}

// fetchPage is injectable for tests.
var fetchPage = func(ctx context.Context, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return "", fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetching page %s: %w", rawURL, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20)) // 2MB limit
	if err != nil {
		return "", fmt.Errorf("reading page body: %w", err)
	}
	return string(body), nil
}

// playerResponse is the subset of ytInitialPlayerResponse we care about.
type playerResponse struct {
	VideoDetails struct {
		VideoID       string `json:"videoId"`
		Title         string `json:"title"`
		ChannelID     string `json:"channelId"`
		Author        string `json:"author"`
		LengthSeconds string `json:"lengthSeconds"`
	} `json:"videoDetails"`
	Microformat struct {
		PlayerMicroformatRenderer struct {
			PublishDate string `json:"publishDate"`
			UploadDate  string `json:"uploadDate"`
		} `json:"playerMicroformatRenderer"`
	} `json:"microformat"`
}

// extractPlayerResponse decodes the ytInitialPlayerResponse JSON blob from
// watch page HTML using a streaming decoder (robust against nested braces).
func extractPlayerResponse(html string) (*playerResponse, error) {
	idx := strings.Index(html, "ytInitialPlayerResponse")
	if idx < 0 {
		return nil, fmt.Errorf("ytInitialPlayerResponse not found")
	}
	start := strings.Index(html[idx:], "{")
	if start < 0 {
		return nil, fmt.Errorf("player response JSON not found")
	}

	var pr playerResponse
	dec := json.NewDecoder(strings.NewReader(html[idx+start:]))
	if err := dec.Decode(&pr); err != nil {
		return nil, fmt.Errorf("decoding player response: %w", err)
	}
	return &pr, nil
}

// ResolveMetadata fetches the video's watch page and extracts its title,
// channel ID/name, publish date, and duration. It works even for videos
// without available transcripts.
func ResolveMetadata(ctx context.Context, videoID string) (*Metadata, error) {
	watchURL := "https://www.youtube.com/watch?v=" + videoID
	slog.Debug("resolving video metadata", "video", videoID)

	html, err := fetchPage(ctx, watchURL)
	if err != nil {
		return nil, err
	}

	meta := &Metadata{VideoID: videoID}

	if pr, err := extractPlayerResponse(html); err == nil {
		applyPlayerResponse(pr, meta)
	} else {
		slog.Debug("player response extraction failed, using regex fallbacks", "error", err)
	}

	// Regex fallbacks when the player response blob could not be parsed.
	if meta.ChannelID == "" {
		if m := regexp.MustCompile(`"channelId"\s*:\s*"(UC[\w-]{22})"`).FindStringSubmatch(html); len(m) > 1 {
			meta.ChannelID = m[1]
		}
	}
	if meta.ChannelName == "" {
		if m := regexp.MustCompile(`"author"\s*:\s*"((?:[^"\\]|\\.)*)"`).FindStringSubmatch(html); len(m) > 1 {
			meta.ChannelName = unescapeJSONString(m[1])
		}
	}
	if meta.Title == "" {
		if m := regexp.MustCompile(`<title>([^<]+)</title>`).FindStringSubmatch(html); len(m) > 1 {
			meta.Title = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(m[1]), "- YouTube"))
		}
	}

	if meta.ChannelID == "" {
		return nil, fmt.Errorf("could not resolve metadata for video %s (video unavailable or page layout changed)", videoID)
	}

	return meta, nil
}

// applyPlayerResponse copies videoDetails/microformat fields onto meta.
func applyPlayerResponse(pr *playerResponse, meta *Metadata) {
	if pr.VideoDetails.VideoID != "" {
		meta.VideoID = pr.VideoDetails.VideoID
	}
	meta.Title = pr.VideoDetails.Title
	meta.ChannelID = pr.VideoDetails.ChannelID
	meta.ChannelName = pr.VideoDetails.Author

	if secs := pr.VideoDetails.LengthSeconds; secs != "" {
		var d int
		if _, err := fmt.Sscanf(secs, "%d", &d); err == nil {
			meta.Duration = &d
		}
	}

	dateStr := pr.Microformat.PlayerMicroformatRenderer.PublishDate
	if dateStr == "" {
		dateStr = pr.Microformat.PlayerMicroformatRenderer.UploadDate
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, dateStr); err == nil {
			meta.PublishedAt = &t
			break
		}
	}
}

// unescapeJSONString decodes simple JSON string escapes (\uXXXX, \", \\).
func unescapeJSONString(s string) string {
	var out string
	if err := json.Unmarshal([]byte(`"`+s+`"`), &out); err != nil {
		return s
	}
	return out
}
