package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/CrymfoxLabs/YTGlean/internal/db"
	"github.com/CrymfoxLabs/YTGlean/internal/digest"
	"github.com/CrymfoxLabs/YTGlean/internal/fetcher"
	"github.com/spf13/cobra"
)

var videoCmd = &cobra.Command{
	Use:   "video <url-or-id>",
	Short: "Fetch and store the transcript of a single YouTube video",
	Long:  `Fetch and store the transcript of a single YouTube video by URL or video ID. The video's channel is recorded (but not tracked) so the transcript stays searchable; a suggestion is shown for tracking the channel if you don't already.`,
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		store, err := db.Open(cfg.Database.Path)
		if err != nil {
			return err
		}
		defer store.Close()

		ctx := cmd.Context()
		input := args[0]
		summarize, _ := cmd.Flags().GetBool("summarize")
		maxChars, _ := cmd.Flags().GetInt("max-chars")
		asJSON, _ := cmd.Flags().GetBool("json")

		f := newFetcher(store)
		res, err := f.FetchOne(ctx, input)
		if err != nil {
			return err
		}

		var summary string
		if summarize && res.Transcript != nil {
			if cfg.Summarizer.APIKey == "" {
				fmt.Println("Note: --summarize skipped, no summarizer API key configured.")
			} else {
				dres, err := digest.Generate(ctx, store, cfg.Summarizer, digest.Options{
					VideoID:  res.VideoID,
					Language: res.Transcript.Language,
					Force:    true,
				})
				if err != nil {
					return fmt.Errorf("summarizing video %s: %w", res.VideoID, err)
				}
				summary = dres.Summary.Summary
			}
		}

		if asJSON {
			out := newOneResultJSON(res)
			out.Summary = summary
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(out)
		}

		printOneResult(res, summary, maxChars)
		return nil
	},
}

// oneResultJSON is the JSON shape of a single-video fetch result.
type oneResultJSON struct {
	VideoID        string `json:"video_id"`
	Title          string `json:"title"`
	ChannelID      string `json:"channel_id"`
	ChannelName    string `json:"channel_name"`
	ChannelTracked bool   `json:"channel_tracked"`
	NewChannel     bool   `json:"new_channel"`
	AlreadyStored  bool   `json:"already_stored"`
	Language       string `json:"language,omitempty"`
	Provider       string `json:"provider,omitempty"`
	CharCount      int    `json:"char_count,omitempty"`
	Transcript     string `json:"transcript,omitempty"`
	Summary        string `json:"summary,omitempty"`
}

func newOneResultJSON(res *fetcher.OneResult) *oneResultJSON {
	out := &oneResultJSON{
		VideoID:        res.VideoID,
		Title:          res.Title,
		ChannelID:      res.ChannelID,
		ChannelName:    res.ChannelName,
		ChannelTracked: res.ChannelTracked,
		NewChannel:     res.NewChannel,
		AlreadyStored:  res.AlreadyStored,
	}
	if res.Transcript != nil {
		out.Language = res.Transcript.Language
		out.Provider = res.Transcript.Provider
		out.CharCount = len(res.Transcript.FullText)
		out.Transcript = res.Transcript.FullText
	}
	return out
}

func printOneResult(res *fetcher.OneResult, summary string, maxChars int) {
	tracked := "not tracked"
	if res.ChannelTracked {
		tracked = "tracked"
	}

	fmt.Printf("Video:    %s (%s)\n", res.Title, res.VideoID)
	fmt.Printf("Channel:  %s (%s) — %s\n", res.ChannelName, res.ChannelID, tracked)
	if res.AlreadyStored {
		fmt.Println("Stored:   already in database")
	} else if res.NewChannel {
		fmt.Println("Stored:   yes (searchable via search_transcripts / FTS)")
	} else {
		fmt.Println("Stored:   yes")
	}

	if summary != "" {
		fmt.Printf("\nSummary:\n%s\n", summary)
	}

	if res.Transcript != nil {
		text := res.Transcript.FullText
		if maxChars > 0 && len(text) > maxChars {
			cut := maxChars
			for cut > 0 && text[cut-1] != ' ' {
				cut--
			}
			if cut == 0 {
				cut = maxChars
			}
			text = text[:cut] + fmt.Sprintf("\n\n[Truncated at %d chars. Total: %d chars]", maxChars, len(res.Transcript.FullText))
		}
		fmt.Printf("\nTranscript (%s, %d chars):\n%s\n", res.Transcript.Language, len(res.Transcript.FullText), text)
	}

	if !res.ChannelTracked && res.ChannelID != "" {
		fmt.Printf("\n---\nSuggestion: this video is from %q which you don't track yet.\n"+
			"Run 'ytglean channel add %s' to start tracking it.\n", res.ChannelName, res.ChannelID)
	}
}

func init() {
	rootCmd.AddCommand(videoCmd)

	videoCmd.Flags().Bool("summarize", false, "also generate an LLM summary (requires summarizer API key)")
	videoCmd.Flags().Int("max-chars", 0, "maximum transcript characters to print (0 = full)")
	videoCmd.Flags().Bool("json", false, "output as JSON")
}
