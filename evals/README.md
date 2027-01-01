# evals

Your own tier labels, used to measure how often the tier predictor agrees with
you. The set in this repository is empty: labels name the tasks of one person's
account, so yours are of use only to you.

## Add your labels

Put them in `tier-labels.json`:

```json
{
  "project_key": "DEMO",
  "labels": [
    {"task_key": "DEMO-1", "tier": "fix", "source": "owner"}
  ]
}
```

The format is read by `NewFileLabels` in `internal/tiercalib/filelabels.go`.
Only labels with `"source": "owner"` count, and `tier` is the name of a tier of
your project, such as those in `internal/tasktier/builtin.go`. Do not add task
titles or descriptions: the file is built into the binary.

## See the agreement

- **On the page:** set `TIER_LABELS_TENANT_ID` to the tenant the labels belong
  to, rebuild and restart the hub, and open
  `/projects/<project id>/tiers/calibration`. Without that setting no labels
  are shown.
- **From the command line:** `internal/tierpredict/eval_test.go` asks the model
  about every labelled task and prints the agreement per tier. It needs an
  `ANTHROPIC_API_KEY`, which pays for the calls, and a file with the text of
  your tasks. The comment in the test shows the format and the command.
