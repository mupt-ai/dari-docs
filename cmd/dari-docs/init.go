package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mupt-ai/dari-docs/internal/config"
	"github.com/mupt-ai/dari-docs/internal/setup"
	"github.com/spf13/cobra"
)

type initOptions struct {
	Dir       string
	Org       string
	Repo      string
	Benchmark string
	Model     string
	Force     bool
}

func newInitCommand() *cobra.Command {
	o := initOptions{}
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Set up a repository: write .dari-docs/config.json and the GitHub workflow",
		Long: `init checks the selected benchmark in SelfBench, picks a model from its catalog, and
writes .dari-docs/config.json and .github/workflows/dari-docs.yml. It uses your self-bench login
(or SELFBENCH_API_KEY and SELFBENCH_ORG); without one it writes the files with placeholders.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runInit(cmd.Context(), o) },
	}
	cmd.Flags().StringVar(&o.Dir, "dir", ".", "repository root")
	cmd.Flags().StringVar(&o.Org, "org", "", "SelfBench workspace (default: SELFBENCH_ORG, then your self-bench login's)")
	cmd.Flags().StringVar(&o.Repo, "repo", "", "repository, owner/name (default: the origin remote)")
	cmd.Flags().StringVar(&o.Benchmark, "benchmark", "", "custom benchmark slug from /custom/<slug> (default: Documentation Review, then the repository dataset)")
	cmd.Flags().StringVar(&o.Model, "model", "", "SelfBench catalog model ID (default: the newest Claude Sonnet in the catalog)")
	cmd.Flags().BoolVar(&o.Force, "force", false, "overwrite existing files")
	return cmd
}

func runInit(ctx context.Context, o initOptions) error {
	configPath := config.Path(o.Dir)
	workflowPath := filepath.Join(o.Dir, ".github", "workflows", "dari-docs.yml")
	for _, p := range []string{configPath, workflowPath} {
		if _, err := os.Stat(p); err == nil && !o.Force {
			return fmt.Errorf("%s exists; pass --force to overwrite it", p)
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if o.Repo == "" {
		o.Repo, _ = repository(ctx, "", config.Config{})
	}

	if err := config.ValidateBenchmark(o.Benchmark); err != nil {
		return err
	}
	selection := config.Config{Benchmark: o.Benchmark}
	dataset := selection.Dataset(o.Repo)
	var todo []string
	var plan *setup.Plan
	sb, err := connection(config.Config{Org: o.Org})
	switch {
	case err != nil:
		todo = append(todo, "Sign in so dari-docs can reach SelfBench: `self-bench login` (or set SELFBENCH_API_KEY and SELFBENCH_ORG), then rerun `dari-docs init --force`.")
		fmt.Println("dari-docs:", err)
	case dataset == "":
		todo = append(todo, "Set `repo` in .dari-docs/config.json to owner/name.")
	default:
		o.Org = sb.Org
		exists, err := resolveDataset(ctx, sb, &selection, o.Repo)
		if err != nil {
			return err
		}
		// Before the first docs task, read workspace settings through the source.
		if exists {
			dataset = selection.Dataset(o.Repo)
		}
		connected, err := sb.Connected(ctx, dataset)
		switch {
		case err != nil:
			fmt.Println("dari-docs: could not reach SelfBench:", err)
		case !connected:
			if o.Benchmark != "" {
				todo = append(todo, fmt.Sprintf("Create custom benchmark %q in workspace %s: %s/custom", o.Benchmark, sb.Org, sb.BaseURL))
			} else {
				todo = append(todo, fmt.Sprintf("Connect %s in SelfBench: %s (workspace %s).", o.Repo, sb.BaseURL, sb.Org))
			}
		default:
			fmt.Printf("Found the benchmark in SelfBench workspace %s: %s\n", sb.Org, datasetURL(sb, selection, o.Repo, ""))
			catalog, err := sb.Catalog(ctx, dataset)
			if err != nil {
				fmt.Println("dari-docs: reading the model catalog:", err)
				break
			}
			gen, err := sb.GenerationOptions(ctx, dataset)
			if err != nil {
				fmt.Println("dari-docs: reading generation options:", err)
				break
			}
			chosen := setup.Choose(catalog, gen, o.Model)
			plan = &chosen
			for _, m := range chosen.Missing {
				todo = append(todo, "Add "+m+", then rerun `dari-docs init --force`.")
			}
		}
	}

	cfg := config.Template(o.Org, o.Repo, o.Model)
	cfg.Benchmark = o.Benchmark
	if plan != nil {
		cfg.Models = []config.Model{plan.Model}
		cfg.Sandbox, cfg.SandboxCredentialID, cfg.Generation = plan.Sandbox, plan.SandboxCredentialID, plan.Generation
		fmt.Printf("Checks will run %s on %s", plan.Model.CatalogID, plan.Model.Harnesses[0])
		if plan.Sandbox != "" {
			fmt.Printf(", in %s", plan.Sandbox)
		}
		fmt.Println("; edit `models` in the config to add or swap models.")
	} else if o.Model == "" {
		catalog := "self-bench catalog --repo OWNER/NAME"
		if o.Benchmark != "" {
			catalog = "self-bench catalog --custom " + o.Benchmark
		}
		todo = append(todo, "Set `models[0].catalogId` in .dari-docs/config.json (`"+catalog+"` lists them).")
	}
	if err := config.Save(configPath, cfg); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(workflowPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(workflowPath, []byte(workflow()), 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s\nwrote %s\n", configPath, workflowPath)

	secret := "gh secret set SELFBENCH_API_KEY"
	if o.Repo != "" {
		secret += " --repo " + o.Repo
	}
	if selection.DocsDataset != "" {
		todo = append(todo, "Add and approve tasks in Documentation Review: "+datasetURL(sb, selection, o.Repo, ""))
	} else if o.Benchmark != "" {
		todo = append(todo, "Describe a task in the custom benchmark, then approve it when ready:\n       dari-docs tasks add --greenfield \"Build a small app that follows the quickstart\"")
	} else {
		todo = append(todo, "Add and approve tasks from merged PRs in the repository's SelfBench Dataset. For consumer tasks, connect the repository in Documentation Review.")
	}
	todo = append(todo,
		"Give the workflow a SelfBench API key (create one under Settings → API Keys):\n       "+secret,
		"Commit .dari-docs/config.json and .github/workflows/dari-docs.yml. Pull requests that change docs get a comment.",
	)
	fmt.Println("\nNext:")
	for i, t := range todo {
		fmt.Printf("  %d. %s\n", i+1, t)
	}
	return nil
}

// workflowTemplate pins the action to the release this CLI came from (%s).
const workflowTemplate = `name: dari-docs

on:
  pull_request:
    types: [opened, synchronize, reopened, ready_for_review, closed]

permissions:
  contents: read
  pull-requests: write

concurrency:
  group: dari-docs-${{ github.event.pull_request.number }}
  cancel-in-progress: true

jobs:
  docs:
    if: github.event.pull_request.draft == false || github.event.action == 'closed'
    runs-on: ubuntu-latest
    timeout-minutes: 300
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - uses: mupt-ai/dari-docs@%s
        with:
          selfbench-api-key: ${{ secrets.SELFBENCH_API_KEY }}
`

// workflow is the workflow init writes. A release pins its own tag; a build from source, main.
func workflow() string {
	ref := "main"
	if strings.HasPrefix(version, "v") || strings.Count(version, ".") == 2 {
		ref = "v" + strings.TrimPrefix(version, "v")
	}
	return fmt.Sprintf(workflowTemplate, ref)
}
