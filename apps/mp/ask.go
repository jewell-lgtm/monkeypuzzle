package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jewell-lgtm/monkeypuzzle/internal/adapters"
	"github.com/jewell-lgtm/monkeypuzzle/internal/core"
	piececmd "github.com/jewell-lgtm/monkeypuzzle/internal/core/piece"
	"github.com/jewell-lgtm/monkeypuzzle/pkg/cli"
	"github.com/spf13/cobra"
)

type askInput struct {
	Question string `json:"question,omitempty"`
	Piece    string `json:"piece,omitempty"`
	Show     bool   `json:"show,omitempty"`
	Clear    bool   `json:"clear,omitempty"`
}

func init() {
	cmd := &cobra.Command{
		Use:   "ask [question]",
		Short: "Record, show, or clear a question for the human",
		Args:  cobra.MaximumNArgs(1),
		RunE:  runAsk,
	}
	cmd.Flags().String("piece", "", "Piece to ask for (default: the piece you're in)")
	cmd.Flags().Bool("show", false, "Show the current question")
	cmd.Flags().Bool("clear", false, "Clear the current question")
	cmd.Flags().Bool("json", false, "Output JSON even on a terminal")
	cmd.Flags().Bool("schema", false, "Print example stdin JSON")
	_ = cmd.RegisterFlagCompletionFunc("piece", completePieceNames)
	rootCmd.AddCommand(cmd)
}

func runAsk(cmd *cobra.Command, args []string) error {
	if schema, _ := cmd.Flags().GetBool("schema"); schema {
		return cli.PrintJSON(askInput{Question: "Which option should I use?"})
	}
	var input askInput
	if cli.HasStdinData() {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return fmt.Errorf("failed to read stdin: %w", err)
		}
		if len(bytes.TrimSpace(data)) > 0 {
			if err := json.Unmarshal(data, &input); err != nil {
				return fmt.Errorf("invalid ask JSON: %w", err)
			}
		}
	}
	if len(args) > 0 {
		if strings.TrimSpace(args[0]) == "" {
			return fmt.Errorf("question cannot be blank")
		}
		input.Question = args[0]
	}
	if cmd.Flags().Changed("show") {
		input.Show, _ = cmd.Flags().GetBool("show")
	}
	if cmd.Flags().Changed("clear") {
		input.Clear, _ = cmd.Flags().GetBool("clear")
	}
	if input.Question != "" && strings.TrimSpace(input.Question) == "" {
		return fmt.Errorf("question cannot be blank")
	}
	if input.Show && input.Clear || input.Question != "" && (input.Show || input.Clear) {
		return fmt.Errorf("use only one of a question, --show, or --clear")
	}
	if input.Question == "" && !input.Show && !input.Clear {
		return fmt.Errorf("provide a question, --show, or --clear")
	}

	ctx := cmd.Context()
	jsonOutput, _ := cmd.Flags().GetBool("json")
	pieceFlag, _ := cmd.Flags().GetString("piece")
	selector, err := pieceSelector(nil, selectorFlag{"--piece", pieceFlag}, selectorFlag{"stdin piece", input.Piece})
	if err != nil {
		return err
	}
	fs := adapters.NewOSFS("")
	loc, err := locatePiece(ctx, fs, selector)
	if err != nil {
		return err
	}
	if loc.placed() {
		forward := []string{"ask"}
		if jsonOutput {
			forward = append(forward, "--json")
		}
		switch {
		case input.Show:
			forward = append(forward, "--show")
		case input.Clear:
			forward = append(forward, "--clear")
		default:
			forward = append(forward, "--", input.Question)
		}
		os.Exit(runRemote(&remoteTarget{host: loc.placement.Box, dir: loc.placement.RemotePath, placement: true}, forward))
	}

	deps := core.NewDeps(fs, adapters.NewTextOutput(os.Stderr), adapters.NewOSExec(), nil, nil)
	status, err := piececmd.NewHandler(deps).Status(ctx, loc.workDir)
	if err != nil {
		return err
	}
	if !status.InPiece {
		return fmt.Errorf("run mp ask inside a piece or pass --piece")
	}
	var question *piececmd.HumanQuestion
	if input.Show {
		meta, err := piececmd.ReadPieceMetadata(status.WorktreePath, fs)
		if err != nil {
			return err
		}
		question = meta.NeedsHuman
	} else {
		question, err = piececmd.UpdateHumanQuestion(status.WorktreePath, fs, input.Question)
		if err != nil {
			return err
		}
	}

	switch {
	case input.Clear:
		fmt.Fprintln(os.Stderr, "Cleared the question")
	case !input.Show:
		fmt.Fprintln(os.Stderr, "Recorded the question")
	case question == nil:
		fmt.Fprintln(os.Stderr, "No question recorded")
	default:
		fmt.Fprintln(os.Stderr, question.Question)
	}
	return emitResult(struct {
		NeedsHuman *piececmd.HumanQuestion `json:"needs_human"`
	}{NeedsHuman: question}, jsonOutput)
}
