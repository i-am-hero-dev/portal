# evals

Data sets that measure the product's own judgements against the owner's.

- `tier-labels.json`: the owner's tier labels for 50 done tasks of project HERO.
  The set is the built-in one (fix, addition, multi, security, infra, runtime,
  contract). Each label carries its source (`owner`), the time it was given,
  and the task's commits at labelling time. Task titles and descriptions are not
  stored here, because they can carry private text. The tier calibration page
  and the tier predictor's eval run read this file.

The predictor's eval run is `internal/tierpredict/eval_test.go` (build tag
`tiereval`): it needs the task text from the database at run time (a JSON file
outside the repo named by `TIER_EVAL_TASKS`) and an `ANTHROPIC_API_KEY`, and
prints agreement per tier and overall. The calibration page reads the file
through `tiercalib.FileLabels` for the tenant in `TIER_LABELS_TENANT_ID` only.
