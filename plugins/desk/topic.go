package main

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/jewell-lgtm/monkeypuzzle/pkg/cli"
	"github.com/spf13/cobra"
)

type topicView struct {
	topicRecord
	Members []topicEvidence `json:"members"`
}

//go:embed topics.sh
var topicPicker string

func topicCmd(topLevel bool) *cobra.Command {
	var asJSON bool
	root := &cobra.Command{Use: "topic", Short: "Group pieces and keep a plan for a larger outcome"}
	root.PersistentFlags().BoolVar(&asJSON, "json", false, "Output JSON even on a terminal")

	resolve := func() (string, Config, error) {
		cfg, err := loadConfig()
		if err != nil {
			return "", cfg, err
		}
		desk, err := resolveDesk(flagDesk, cfg)
		return desk, cfg, err
	}
	for _, action := range []string{"create", "edit"} {
		var brief string
		cmd := &cobra.Command{
			Use:   action + " <topic> --brief <text>",
			Short: action + " a topic brief",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				desk, _, err := resolve()
				if err != nil {
					return err
				}
				id := args[0]
				brief = strings.TrimSpace(brief)
				if !deskID.MatchString(id) {
					return fmt.Errorf("invalid topic id %q", id)
				}
				if brief == "" || len(brief) > maxTopicReply {
					return errors.New("give a topic brief of 1–16384 bytes")
				}
				return withStore(func(s *Store) error {
					if err := s.writeTopic(desk, id, brief, action == "edit"); err != nil {
						return err
					}
					t, _, err := s.readTopic(desk, id)
					if err != nil {
						return err
					}
					if wantJSON(asJSON) {
						return cli.PrintJSON(t)
					}
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s  %s\n", t.ID, t.Brief)
					return nil
				})
			},
		}
		cmd.Flags().StringVar(&brief, "brief", "", "Outcome and what counts as done")
		root.AddCommand(cmd)
	}
	var closed bool
	list := &cobra.Command{
		Use: "list", Short: "List this desk's open topics", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			desk, _, err := resolve()
			if err != nil {
				return err
			}
			return withStore(func(s *Store) error {
				topics, err := s.listTopics(desk, closed)
				if err != nil {
					return err
				}
				if wantJSON(asJSON) {
					return cli.PrintJSON(topics)
				}
				for _, t := range topics {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s  %s\n", t.ID, t.Brief)
				}
				return nil
			})
		},
	}
	list.Flags().BoolVar(&closed, "closed", false, "List closed topics instead")
	root.AddCommand(list)
	if topLevel {
		root.Args = cobra.NoArgs
		root.RunE = func(cmd *cobra.Command, args []string) error {
			if asJSON || !cli.IsInteractive() {
				asJSON = true
				return list.RunE(cmd, args)
			}
			desk, _, err := resolve()
			if err != nil {
				return err
			}
			picker := exec.CommandContext(cmd.Context(), "bash", "-c", topicPicker)
			picker.Stdin, picker.Stdout, picker.Stderr = os.Stdin, os.Stdout, os.Stderr
			picker.Env = append(os.Environ(), "MP_BIN="+mpBinary(), "MP_DESK="+desk)
			return picker.Run()
		}
	}
	for _, action := range []string{"close", "reopen"} {
		root.AddCommand(&cobra.Command{
			Use: action + " <topic>", Short: action + " a topic", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				desk, _, err := resolve()
				if err != nil {
					return err
				}
				return withStore(func(s *Store) error {
					closed := action == "close"
					if err := s.setTopicClosed(desk, args[0], closed); err != nil {
						return err
					}
					if wantJSON(asJSON) {
						return cli.PrintJSON(map[string]any{"desk": desk, "id": args[0], "closed": closed})
					}
					_, _ = fmt.Fprintln(cmd.OutOrStdout(), args[0])
					return nil
				})
			},
		})
	}
	var box string
	var move bool
	add := &cobra.Command{
		Use: "add <topic> <project/piece | piece-id>", Short: "Attach an existing piece",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			desk, _, err := resolve()
			if err != nil {
				return err
			}
			member, err := resolveTopicMember(cmd.Context(), desk, args[0], args[1], box)
			if err != nil {
				return err
			}
			return withStore(func(s *Store) error {
				if err := s.addTopicMember(member, move); err != nil {
					return err
				}
				if wantJSON(asJSON) {
					return cli.PrintJSON(map[string]string{"topic": member.Topic, "piece_id": member.ID, "project": member.Project, "piece": member.Name, "box": member.Box})
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s/%s added to %s\n", member.Project, member.Name, member.Topic)
				return nil
			})
		},
	}
	add.Flags().StringVar(&box, "box", "", "Disambiguate the SSH source")
	add.Flags().BoolVar(&move, "move", false, "Move a piece from its current topic")
	root.AddCommand(add, &cobra.Command{
		Use: "remove <topic> <piece-id>", Short: "Detach a piece from the topic", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			desk, _, err := resolve()
			if err != nil {
				return err
			}
			return withStore(func(s *Store) error {
				if err := s.removeTopicMember(desk, args[0], args[1]); err != nil {
					return err
				}
				if wantJSON(asJSON) {
					return cli.PrintJSON(map[string]string{"topic": args[0], "piece_id": args[1]})
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s removed from %s\n", args[1], args[0])
				return nil
			})
		},
	})
	for _, action := range []string{"show", "ask", "refresh"} {
		use := action + " <topic>"
		count := 1
		if action == "ask" {
			use += " <question>"
			count = 2
		}
		root.AddCommand(&cobra.Command{
			Use: use, Args: cobra.ExactArgs(count),
			Short: map[string]string{"show": "Read the saved plan and current evidence", "ask": "Ask a question about the topic", "refresh": "Generate and save a new topic plan"}[action],
			RunE: func(cmd *cobra.Command, args []string) error {
				desk, cfg, err := resolve()
				if err != nil {
					return err
				}
				return withStore(func(s *Store) error {
					topic, members, err := s.readTopic(desk, args[0])
					if err != nil {
						return err
					}
					byID := readMemberEvidence(cmd.Context(), desk, members, true)
					view := topicView{topicRecord: topic, Members: make([]topicEvidence, 0, len(members))}
					for _, m := range members {
						view.Members = append(view.Members, byID[m.ID])
					}
					if action == "show" {
						return printTopic(cmd, asJSON, view)
					}
					input := topicModelInput{Topic: topic.ID, Brief: topic.Brief, Members: view.Members}
					if topic.reusePlan {
						input.PreviousPlan = topic.Plan
					}
					for _, member := range input.Members {
						if member.Outcome == "on another desk" {
							input.PreviousPlan = ""
							break
						}
					}
					if action == "ask" {
						input.Question = strings.TrimSpace(args[1])
						if input.Question == "" {
							return errors.New("give a question")
						}
					}
					reply, err := cfg.Desks[desk].TopicModel.reply(cmd.Context(), input)
					if err != nil {
						return err
					}
					if action == "refresh" {
						at := now().UTC()
						if err := s.saveTopicPlan(topic, reply, at); err != nil {
							return err
						}
						view.Plan, view.RefreshedAt, view.Stale = reply, &at, false
						return printTopic(cmd, asJSON, view)
					}
					if wantJSON(asJSON) {
						return cli.PrintJSON(map[string]any{"topic": topic.ID, "reply": reply, "members": view.Members})
					}
					_, _ = fmt.Fprintln(cmd.OutOrStdout(), reply)
					return nil
				})
			},
		})
	}
	var logs bool
	evidence := &cobra.Command{
		Use: "evidence <piece-id>...", Hidden: true, Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			desk, _, err := resolve()
			if err != nil {
				return err
			}
			evidence, err := evidenceAtSource(cmd.Context(), desk, args, logs)
			if err != nil {
				return err
			}
			return cli.PrintJSON(evidence)
		},
	}
	evidence.Flags().BoolVar(&logs, "logs", false, "Include recent work-log lines")
	root.AddCommand(evidence)
	return root
}

func printTopic(cmd *cobra.Command, asJSON bool, view topicView) error {
	if wantJSON(asJSON) {
		return cli.PrintJSON(view)
	}
	out := cmd.OutOrStdout()
	_, _ = fmt.Fprintf(out, "%s  %s\n", view.ID, view.Brief)
	if view.RefreshedAt != nil {
		_, _ = fmt.Fprintf(out, "Plan refreshed %s\n", view.RefreshedAt.Format("2006-01-02 15:04 MST"))
		if view.Stale {
			_, _ = fmt.Fprintln(out, "Topic changed since the last refresh.")
		}
		_, _ = fmt.Fprintf(out, "\n%s\n", view.Plan)
	} else {
		_, _ = fmt.Fprintln(out, "No saved plan.")
	}
	for _, m := range view.Members {
		label := m.Project + "/" + m.Name
		if m.Box != "" {
			label += "@" + m.Box
		}
		_, _ = fmt.Fprintf(out, "\n%s  %s  [%s]\n", label, m.Outcome, m.ID)
		if m.State != "" {
			_, _ = fmt.Fprintf(out, "  %s  %s\n", m.State, m.Line)
		}
		if m.PRNumber != 0 {
			_, _ = fmt.Fprintf(out, "  PR #%d\n", m.PRNumber)
		}
		for _, issue := range m.Issues {
			_, _ = fmt.Fprintf(out, "  %s\n", issue)
		}
		for _, event := range m.Events {
			_, _ = fmt.Fprintf(out, "  %s  %s\n", event.At, event.Event)
		}
		for _, line := range m.Logs {
			_, _ = fmt.Fprintf(out, "  %s\n", line)
		}
	}
	return nil
}
