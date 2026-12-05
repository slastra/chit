package main

// Searching notes.

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/slastra/chit/internal/client"
	"github.com/slastra/chit/internal/notes"
	"github.com/slastra/chit/internal/protocol"
)

// sourceNames are how a match's source reads in a listing.
var sourceNames = map[string]string{
	protocol.SourceTitle:      "title",
	protocol.SourceBody:       "text",
	protocol.SourceItems:      "item",
	protocol.SourceLabel:      "label",
	protocol.SourceLink:       "link",
	protocol.SourceOCR:        "photo text",
	protocol.SourceCaption:    "photo",
	protocol.SourceTranscript: "spoken",
	protocol.SourceSemantic:   "related",
}

func searchCmd() *cobra.Command {
	var trashed bool
	cmd := &cobra.Command{
		Use:   "search <words>...",
		Short: "Find notes by what is in them",
		Long: "Find notes by what is in them: every word must be somewhere on the note.\n" +
			"The server searches. When it can't be reached and chitd is running, chit\n" +
			"searches chitd's copy of your notes and says so.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := open(ctx)
			if err != nil {
				return err
			}
			query := strings.Join(args, " ")
			snap, err := s.snapshot(ctx)
			if err != nil {
				return err
			}
			resp, err := s.c.Search(ctx, query)
			if err != nil {
				// the server answered and said no: that is the answer
				var api *client.APIError
				if errors.As(err, &api) || errors.Is(err, client.ErrUnauthorized) || ctx.Err() != nil {
					return err
				}
				resp = notes.Search(snap, query)
			}

			// lay the answer over what this device holds: the trash only
			// when asked for, and nothing it has not synced yet
			byID := map[string]protocol.Note{}
			for _, n := range snap.Notes {
				byID[n.ID] = n
			}
			shown := resp.Results[:0:0]
			for _, r := range resp.Results {
				n, ok := byID[r.Note]
				if !ok || (n.Trashed != "") != trashed {
					continue
				}
				shown = append(shown, r)
			}
			resp.Results = shown
			if jsonOut {
				return printJSON(resp)
			}

			if resp.Mode == protocol.SearchLocal {
				fmt.Fprintln(os.Stderr, "Offline: searched titles, text, items and labels on this device only.")
			} else if resp.Degraded {
				fmt.Fprintln(os.Stderr, "Keyword search only for now.")
			}
			if len(shown) == 0 {
				fmt.Fprintln(os.Stderr, "No notes match.")
				return nil
			}
			for _, r := range shown {
				n := byID[r.Note]
				fmt.Println(notes.Title(n))
				said := false
				for _, m := range r.Matches {
					if m.Source == protocol.SourceTitle || m.Snippet == "" {
						continue
					}
					fmt.Printf("    %s: %s\n", sourceNames[m.Source], oneLine(m.Snippet, 100))
					said = true
				}
				// found by meaning alone: no words to show, so say that
				if !said && len(r.Matches) > 0 && r.Matches[0].Source == protocol.SourceSemantic {
					fmt.Println("    related")
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&trashed, "trashed", false, "search the trash instead")
	return cmd
}
