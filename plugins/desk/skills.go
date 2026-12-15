package main

import (
	"embed"
	"fmt"
	"os"

	"github.com/jewell-lgtm/monkeypuzzle/internal/adapters"
	"github.com/jewell-lgtm/monkeypuzzle/internal/core"
	"github.com/jewell-lgtm/monkeypuzzle/internal/core/skill"
	"github.com/jewell-lgtm/monkeypuzzle/pkg/cli"
	"github.com/spf13/cobra"
)

//go:embed skills/*/SKILL.md
var deskSkills embed.FS

func skillCmd() *cobra.Command {
	var user bool
	cmd := &cobra.Command{
		Use:       "skill install [--user]",
		Short:     "Install the mp-desk and unstick skills in this project or your home directory",
		Args:      cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		ValidArgs: []string{"install"},
		RunE: func(cmd *cobra.Command, args []string) error {
			var root string
			var err error
			if user {
				root, err = os.UserHomeDir()
			} else {
				root, err = adapters.NewGit(adapters.NewOSExec()).RepoRoot(cmd.Context(), ".")
			}
			if err != nil {
				return fmt.Errorf("resolve skill directory: %w", err)
			}
			h := skill.NewHandler(core.Deps{FS: adapters.NewOSFS(""), Output: adapters.NewTextOutput(os.Stderr)})
			var results []skill.Result
			for _, doc := range []struct{ name, dir string }{{"mp-desk", "desk"}, {"unstick", "unstick"}} {
				body, err := deskSkills.ReadFile("skills/" + doc.dir + "/SKILL.md")
				if err != nil {
					return err
				}
				result, err := h.InstallDocument(root, skill.Skill{Name: doc.name, Body: body}, user)
				if err != nil {
					return err
				}
				results = append(results, result)
			}
			return cli.PrintJSON(results)
		},
	}
	cmd.Flags().BoolVar(&user, "user", false, "Install under your home directory")
	return cmd
}
