# Configuration

## `.dari-docs/config.json`

`dari-docs init` writes it. Only `models` is required. When the SelfBench deployment offers no managed models or sandboxes, `init` names the workspace's own credentials in `models`, `sandbox`, and `generation`.

| Field | Default | Does |
| --- | --- | --- |
| `org` | your `self-bench` login's workspace | SelfBench workspace. `SELFBENCH_ORG` overrides it. |
| `repo` | `GITHUB_REPOSITORY`, else the `origin` remote | GitHub repository supplying docs and receiving PR comments, `owner/name`. |
| `benchmark` | Documentation Review, then the repository dataset | Optional custom benchmark slug from `/custom/<slug>` in the same SelfBench workspace. Create it under **Harbor Benchmarks → Custom Benchmarks** and pass it to `dari-docs init --benchmark SLUG`. Tasks, builds, and results live there; PR comments stay in GitHub. |
| `apiUrl` | your `self-bench` login's, else `https://app.selfbench.dev` | A self-hosted SelfBench. `SELFBENCH_API_URL` overrides it. |
| `docs` | `["docs", "README.md", ":(glob)**/*.md", ":(glob)**/*.mdx"]` | [Git pathspecs](https://git-scm.com/docs/gitglossary#Documentation/gitglossary.txt-aiddefpathspecapathspec) for the files a check compares. `:(exclude)CHANGELOG.md` leaves one out. |
| `models` | required | Up to 12 `{ catalogId, credentialId?, harnesses?, thinking? }`. `credentialId` defaults to `managed-model`, `harnesses` to `["claude-code"]`. List models with `self-bench catalog --repo OWNER/NAME`. |
| `tasks` | every approved task in the selected benchmark | Tasks checks run, as `runId/taskId`. `dari-docs tasks add` appends the ones it creates. |
| `sandbox`, `sandboxCredentialId` | `managed`, `managed-sandbox` | Where trials run |
| `judgeCredentialId` | none | Needed when a task is graded by an LLM judge |
| `generation` | the deployment's managed settings | Passed to SelfBench when it builds the ablations and writes tasks: its [`generation` body](https://docs.selfbench.dev/api/build) (author and verifier model, reasoning, model and sandbox credentials) |
| `failOnRegression` | `false` | Exit 2 when a task passes before the change and fails after |
| `timeoutMinutes` | `240` | How long a check waits for builds and trials |

## Dataset Selection

An explicit `benchmark` takes precedence. Otherwise the CLI reads `GET /api/orgs/<org>/repos`, matches `repo` case-insensitively and uses its `docsDataset`. No mapping means the repository dataset. A failed lookup stops the command rather than running a different dataset. When switching datasets, update or remove old `tasks` entries.

Only `tasks add` creates a missing Documentation Review dataset. It submits a consumer scenario without attaching local files; use SelfBench to author from reference docs. Approve the task before running a check. Authoring and running checks can incur charges.

SelfBench-generated workflows can keep their explicit `docs-<slug>` benchmark and `generation` with `verificationOnly: true`, `sandbox` and `sandboxCredentialId`. These use native snapshots without discovery. Verification-only settings cannot author tasks.

## Credentials

dari-docs calls SelfBench as the owner of an API key. It takes, in order:

1. `SELFBENCH_API_KEY`, `SELFBENCH_ORG`, `SELFBENCH_API_URL`
2. `org` and `apiUrl` in the config
3. what `self-bench login` saved (`$XDG_CONFIG_HOME/self-bench/config.json`), used only for the deployment it was made for

In GitHub Actions only the first two apply: store the key as the `SELFBENCH_API_KEY` secret.

## The action

```yaml
- uses: actions/checkout@v4
  with:
    fetch-depth: 0          # the check diffs against the merge base
- uses: mupt-ai/dari-docs@v0.2.1   # init pins the release it came from
  with:
    selfbench-api-key: ${{ secrets.SELFBENCH_API_KEY }}
```

| Input | Default |
| --- | --- |
| `selfbench-api-key` | required |
| `selfbench-org` | `org` in the config |
| `selfbench-api-url` | `apiUrl` in the config |
| `config` | `.dari-docs/config.json` |
| `github-token` | the job's token; needs `pull-requests: write` to comment |

Run it on `pull_request` with `closed` among the types, so closing a pull request cleans up. The workflow `init` writes does, skips drafts, and cancels a running check when a newer push arrives.
