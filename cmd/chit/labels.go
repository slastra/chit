package main

// Labels, and the labels the server suggests.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/slastra/chit/internal/client"
	"github.com/slastra/chit/internal/config"
	"github.com/slastra/chit/internal/notes"
	"github.com/slastra/chit/internal/protocol"
)

func labelsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "labels",
		Short: "List your labels",
		Long:  "List your labels and how many notes are under each. Labels are your own: nobody you share a note with sees them.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			s, err := open(ctx)
			if err != nil {
				return err
			}
			snap, err := s.snapshot(ctx)
			if err != nil {
				return err
			}
			all := notes.Labels(snap)
			if jsonOut {
				if all == nil {
					all = []protocol.Label{}
				}
				return printJSON(all)
			}
			if len(all) == 0 {
				fmt.Fprintln(os.Stderr, `No labels. Make one with: chit label <note> <name> --new`)
				return nil
			}
			under := notes.NotesUnder(snap)
			w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			for _, l := range all {
				fmt.Fprintf(w, "%s\t%s\n", l.Name, plural(under[l.ID], "note"))
			}
			return w.Flush()
		},
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "rename <label> <new name>",
			Short: "Rename a label",
			Args:  cobra.ExactArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				ctx := cmd.Context()
				s, snap, err := openWithSnapshot(ctx)
				if err != nil {
					return err
				}
				l, err := notes.FindLabel(snap, args[0])
				if err != nil {
					return err
				}
				name := strings.TrimSpace(args[1])
				if name == "" {
					return errors.New("a label needs a name")
				}
				if other, ok := notes.LabelNamed(snap, name); ok && other.ID != l.ID {
					return fmt.Errorf("there is already a label named %q", other.Name)
				}
				if err := s.send(ctx, s.op(protocol.Labels, l.ID, "name", name)); err != nil {
					return err
				}
				fmt.Printf("Renamed %q to %q.\n", l.Name, name)
				return nil
			},
		},
		&cobra.Command{
			Use:   "rm <label>",
			Short: "Delete a label (its notes stay)",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				ctx := cmd.Context()
				s, snap, err := openWithSnapshot(ctx)
				if err != nil {
					return err
				}
				l, err := notes.FindLabel(snap, args[0])
				if err != nil {
					return err
				}
				if err := s.send(ctx, s.op(protocol.Labels, l.ID, "deleted", true)); err != nil {
					return err
				}
				fmt.Printf("Deleted the label %q. %s under it kept.\n", l.Name, plural(notes.NotesUnder(snap)[l.ID], "note"))
				return nil
			},
		},
	)
	return cmd
}

func openWithSnapshot(ctx context.Context) (*session, *protocol.Snapshot, error) {
	s, err := open(ctx)
	if err != nil {
		return nil, nil, err
	}
	snap, err := s.snapshot(ctx)
	return s, snap, err
}

// labelCmd is "chit label" (add) and "chit unlabel".
func labelCmd(add bool) *cobra.Command {
	var create bool
	cmd := &cobra.Command{
		Use:   "label <note> <label>...",
		Short: "File a note under a label (--new makes the label)",
		Args:  cobra.MinimumNArgs(2),
	}
	if !add {
		cmd.Use, cmd.Short = "unlabel <note> <label>...", "Take a note out from under a label"
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		s, snap, err := openWithSnapshot(ctx)
		if err != nil {
			return err
		}
		n, err := notes.FindNote(snap, args[0])
		if err != nil {
			return err
		}
		ids := notes.StateOf(snap, n.ID).Labels
		var ops []protocol.Op
		var names []string
		changed := false
		for _, q := range args[1:] {
			l, err := notes.FindLabel(snap, q)
			switch {
			case err == nil:
			case add && create:
				// a label by exactly this name may already be there; --new
				// never makes a second one
				if have, ok := notes.LabelNamed(snap, q); ok {
					l = have
					break
				}
				l = protocol.Label{ID: config.NewID(), Name: strings.TrimSpace(q)}
				if l.Name == "" {
					return errors.New("a label needs a name")
				}
				ops = append(ops, s.op(protocol.Labels, l.ID, "name", l.Name))
				snap.Labels = append(snap.Labels, l)
			case add:
				return fmt.Errorf("%w (to make it, add --new)", err)
			default:
				return err
			}
			var did bool
			if add {
				ids, did = notes.WithLabel(ids, l.ID)
			} else {
				ids, did = notes.WithoutLabel(ids, l.ID)
			}
			changed = changed || did
			names = append(names, l.Name)
		}
		if changed || len(ops) > 0 {
			ops = append(ops, s.op(protocol.NoteState, n.ID, "labels", ids))
			if err := s.send(ctx, ops...); err != nil {
				return err
			}
		}
		verb := "Filed %q under %s.\n"
		if !add {
			verb = "Took %q out from under %s.\n"
		}
		fmt.Printf(verb, notes.Title(n), strings.Join(names, ", "))
		return nil
	}
	if add {
		cmd.Flags().BoolVar(&create, "new", false, "make the label if you have none by that name")
	}
	return cmd
}

func suggestionsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "suggestions",
		Short: "Labels the server suggests for your new notes",
		Long: "The server can suggest a label for a new note (it asks a model which of your\n" +
			"labels fits, or for a new one). A suggestion is only ever offered: nothing is\n" +
			"filed until you accept it, here or in the app.\n\n" +
			"  chit suggestions                 what is waiting\n" +
			"  chit suggestions accept <note>   file the note as suggested (--as for another label)\n" +
			"  chit suggestions dismiss <note>  no, thanks\n" +
			"  chit suggestions off             stop asking about your notes (on to start again)",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			s, snap, err := openWithSnapshot(ctx)
			if err != nil {
				return err
			}
			resp, err := s.suggestions(ctx)
			if err != nil {
				return err
			}
			if jsonOut {
				return printJSON(resp)
			}
			switch {
			case !resp.Available:
				fmt.Fprintln(os.Stderr, "This server doesn't suggest labels.")
				return nil
			case !resp.Enabled:
				fmt.Fprintln(os.Stderr, "Your label suggestions are off. Turn them on with: chit suggestions on")
				return nil
			}
			byID := map[string]protocol.Note{}
			for _, n := range snap.Notes {
				byID[n.ID] = n
			}
			names := map[string]string{}
			for _, l := range notes.Labels(snap) {
				names[l.ID] = l.Name
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			shown := 0
			for _, sg := range resp.Suggestions {
				n, ok := byID[sg.Note]
				if !ok {
					continue // not on this device yet
				}
				what := ""
				switch {
				case sg.Label != "" && names[sg.Label] != "":
					what = fmt.Sprintf("%s (%d%%)", names[sg.Label], int(sg.Probability*100+0.5))
				case sg.Name != "":
					what = fmt.Sprintf("new label %q", sg.Name)
				default:
					continue // a label deleted since
				}
				fmt.Fprintf(w, "%s\t%s\n", notes.Title(n), what)
				shown++
			}
			if shown == 0 {
				fmt.Fprintln(os.Stderr, "No suggestions waiting.")
				return nil
			}
			return w.Flush()
		},
	}

	var as string
	accept := &cobra.Command{
		Use:   "accept <note>",
		Short: "File a note under its suggested label",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, snap, err := openWithSnapshot(ctx)
			if err != nil {
				return err
			}
			n, sg, err := s.suggestionFor(ctx, snap, args[0])
			if err != nil {
				return err
			}
			var l protocol.Label
			var ops []protocol.Op
			switch {
			case as != "":
				if l, err = notes.FindLabel(snap, as); err != nil {
					return err
				}
			case sg.Label != "":
				if l, err = notes.FindLabel(snap, sg.Label); err != nil {
					return errors.New("the suggested label is gone; pick one with --as")
				}
			default:
				// a new name: unless a label by that name has been made
				// since (another note was offered the same one)
				var ok bool
				if l, ok = notes.LabelNamed(snap, sg.Name); !ok {
					l = protocol.Label{ID: config.NewID(), Name: sg.Name}
					ops = append(ops, s.op(protocol.Labels, l.ID, "name", l.Name))
				}
			}
			ids, _ := notes.WithLabel(notes.StateOf(snap, n.ID).Labels, l.ID)
			ops = append(ops, s.op(protocol.NoteState, n.ID, "labels", ids))
			if err := s.send(ctx, ops...); err != nil {
				return err
			}
			fmt.Printf("Filed %q under %s.\n", notes.Title(n), l.Name)
			// the note is filed either way; the answer is for the record
			if err := s.c.AnswerSuggestion(ctx, sg.ID, protocol.SuggestionAccepted, l.ID); err != nil {
				fmt.Fprintln(os.Stderr, "chit: the label is set, but the server didn't hear the answer:", err)
			}
			return nil
		},
	}
	accept.Flags().StringVar(&as, "as", "", "file it under this label of yours instead")

	dismiss := &cobra.Command{
		Use:   "dismiss <note>",
		Short: "Turn down a note's suggested label",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, snap, err := openWithSnapshot(ctx)
			if err != nil {
				return err
			}
			n, sg, err := s.suggestionFor(ctx, snap, args[0])
			if err != nil {
				return err
			}
			if err := s.c.AnswerSuggestion(ctx, sg.ID, protocol.SuggestionDismissed, ""); err != nil {
				return err
			}
			fmt.Printf("Dismissed the suggestion for %q.\n", notes.Title(n))
			return nil
		},
	}

	toggle := func(on bool) *cobra.Command {
		use, short, done := "on", "Have the server suggest labels for your new notes", "Label suggestions are on."
		if !on {
			use, short, done = "off", "Stop the server asking any model about your notes' labels", "Label suggestions are off. No model will be asked about your labels."
		}
		return &cobra.Command{
			Use: use, Short: short, Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				ctx := cmd.Context()
				s, err := open(ctx)
				if err != nil {
					return err
				}
				if err := s.c.SetSuggestions(ctx, on); err != nil {
					return suggestionsErr(err)
				}
				fmt.Println(done)
				return nil
			},
		}
	}
	cmd.AddCommand(accept, dismiss, toggle(true), toggle(false))
	return cmd
}

// suggestions asks the server, which is the only one that has them: chitd
// keeps no copy.
func (s *session) suggestions(ctx context.Context) (*protocol.SuggestionsResponse, error) {
	resp, err := s.c.Suggestions(ctx)
	return resp, suggestionsErr(err)
}

// suggestionsErr reads a 404 as what it means here: a server from before
// suggestions.
func suggestionsErr(err error) error {
	var api *client.APIError
	if errors.As(err, &api) && api.Status == 404 {
		return errors.New("this server doesn't suggest labels (it is older than the feature)")
	}
	return err
}

// suggestionFor finds the note and the suggestion waiting for it.
func (s *session) suggestionFor(ctx context.Context, snap *protocol.Snapshot, query string) (protocol.Note, protocol.Suggestion, error) {
	n, err := notes.FindNote(snap, query)
	if err != nil {
		return n, protocol.Suggestion{}, err
	}
	resp, err := s.suggestions(ctx)
	if err != nil {
		return n, protocol.Suggestion{}, err
	}
	for _, sg := range resp.Suggestions {
		if sg.Note == n.ID {
			return n, sg, nil
		}
	}
	return n, protocol.Suggestion{}, fmt.Errorf("no suggestion is waiting for %q", notes.Title(n))
}
