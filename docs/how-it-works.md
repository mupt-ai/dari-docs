# How a check works

## Which files count

A check compares the paths matching `docs` in the config (git pathspecs) between the pull request's merge base and its head: exactly what the pull request changed, not what landed on main since it branched. Symlinks and submodules under those paths are skipped and listed in the comment. A pull request that changes none of them gets no check.

## The two builds

Documentation Review builds two complete docs snapshots. The CLI sends regular files as a compressed tar archive with its SHA-256 digest to `POST …/environments/docs`. Both sides include unchanged matching docs from the merge base. Added or deleted files appear only on the side where they exist. Tasks should start without the selected docs. A name like `dari-docs c70e8f661f #12 before 4815f55a7c` scopes a build to the source repository, PR, side and snapshot.

For repository and ordinary custom benchmarks, each side becomes a script ablation: a Bash script SelfBench runs in `/app` as it builds each task's image, before the agent starts.

- **before** removes the changed files the merge base lacks, and writes the rest as the merge base has them.
- **after** does the same with the pull request's head.

Files outside the change stay as each task has them for the repository's own benchmark. With `benchmark` set, a custom task can start without the GitHub checkout, so **both sides also get unchanged files matching `docs` from the merge base**. Use a focused docs pathspec so the snapshots fit the limit, and choose docs you want to share with the benchmark's workspace. The two sides still differ only by the PR's selected docs changes; code changes are not copied.

The files travel in the script as a compressed archive, and SelfBench takes scripts up to 64 KB, so a very large docs change is refused. Names look like `dari-docs #12 after 1a2b3c4d5e`: the hash is of the script, so a push that leaves the docs as they were reuses the build. `dari-docs check --dry-run` prints both scripts.

SelfBench builds every approved task in each ablation. A task that fails to build on either side is left out, with the reason, in the comment.

## The run

One SelfBench batch runs every configured model on every task built on both sides, under each side, with `baseline: false`. Its ID comes from the repository, the pull request, both snapshots, and the models and tasks, so rerunning a job reads the same batch instead of starting another (`--fresh` starts a new one).

## The comment

The bot keeps one comment per pull request and edits it as the check goes. It carries the batch's ID for the next run, which stops that batch when a newer push starts its own. Only a comment the bot wrote is read back.

The result lists, for each model and harness, the tasks passed before and after, the change in percentage points, and cost; then the tasks whose result changed, the tasks that fail on both sides, trials that errored, and tasks left out. Failure explanations are SelfBench's.

Only scored before/after pairs can flip. Documentation Review requires completed, error-free trials with a valid score in [0, 1], verified model identity and a nonnegative API cost. A provider block counts as zero without verification or pricing unless the model was explicitly mismatched. A rubric supplies its score and pass verdict when present. Missing scores and errors are not test failures; with no pairs the result is inconclusive. Older repository and custom runs need not include verification or cost.

## Cleanup

When the pull request closes, the action stops its batch and deletes its ablations in the selected benchmark. For custom benchmarks, build names include the docs repository as a namespace so two repositories can share a benchmark without one deleting the other's builds. `dari-docs cleanup --pr N` does the same by hand.
