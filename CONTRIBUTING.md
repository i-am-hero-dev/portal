# Contributing

Thanks for helping. Bug reports and pull requests are both welcome.

## Sign off your commits (DCO)

Every commit must carry a `Signed-off-by` line: you certify the
[Developer Certificate of Origin](https://developercertificate.org/), i.e. that
you have the right to submit the change under this project's license
(AGPL-3.0). Add it with:

```bash
git commit -s
```

A check on every pull request fails when a commit has no sign-off.

## What happens to your pull request

1. CI builds, vets and runs the unit tests.
2. A maintainer reviews it here.
3. Once accepted, it ships in the next release. This repository receives
   one commit per release, so pull requests are not merged here directly:
   the release notes credit you, and the release closes your pull request.

## Code conventions

- Layers: handler, service, storage; never skip one.
- MongoDB driver v2 (`bson.ObjectID`), BSON tags in camelCase.
- Time via `pkg/utc`, never `time.Now()`. Logging via `zap` with typed fields.
- Domain errors via `pkg/errx`; wrap with `fmt.Errorf("context: %w", err)`.
- At most 255 lines per `.go` file.
- After changing `.templ` files run `templ generate` and commit the generated
  files.
- Text from users and agents is untrusted: render it through templ, never
  build HTML with string concatenation.
- Commit messages: `<type>(<scope>): <description>`, types feat, fix,
  refactor, test, docs, chore.

Run `make test` and `make lint` before opening the pull request.

## Security issues

Do not open a public issue; see [SECURITY.md](SECURITY.md).
