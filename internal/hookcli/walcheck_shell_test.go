package hookcli

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRunsDeploy(t *testing.T) {
	for _, c := range []string{
		"make deploy",
		"make lint && make deploy > deploy.log 2>&1; echo $?",
		"cd /srv/app && make -C web deploy ENV=prod",
		"make deploy-rollback",
		"if [ $rc = 0 ]; then make deploy; fi",
		"(make deploy 2>&1) | tail -3",
		"out=$(make deploy 2>&1)",
		"sudo -n env A=1 make deploy",
		"(gtimeout -k 5 2400 make deploy > d.log 2>&1)",
		"lockf -t 3600 $S/deploy.lock make deploy",
		"sudo -u deploy nice -n 10 make deploy",
		"bash -lc 'cd app && make deploy'",
		"cat > notes.md <<'EOF'\nsome text\nEOF\nmake deploy",
		"cat > $D/ship.sh <<'EOF'\nmake deploy\nEOF\nbash $D/ship.sh 2>&1 | tail -3",
		"cat <<'EOF' > ship.sh\nmake deploy\nEOF\nchmod +x ship.sh; ship.sh",
		"bash -s <<'EOF'\nmake deploy\nEOF",
		"ls *(.om[1]) && make deploy", // zsh only
	} {
		assert.True(t, runsDeploy(c), c)
	}
	for _, c := range []string{
		"echo make deploy",
		"echo \"then run: make deploy\"",
		"timeout 60 echo make deploy",
		"pgrep -fl 'ansible-playbook|make deploy' | head",
		"make -n deploy",
		"make --dry-run deploy",
		"make deploy --help",
		"make -h deploy",
		"make deploy --version",
		"make deploy-status && make deploy-logs",
		"make -f deploy test",
		"ls # make deploy",
		"git commit -m 'explain make deploy'",
		"cat > notes.md <<'EOF'\nmake deploy\nEOF",
		"cat > ship.sh <<'EOF'\nmake deploy\nEOF\nbash other.sh",
		"python3 - <<'EOF'\nmake deploy\nEOF",
		"bash -c 'echo make deploy'",
		"bash deploy.sh make deploy",
		"make deploy 'unclosed",
	} {
		assert.False(t, runsDeploy(c), c)
	}
}

func TestRunsPush(t *testing.T) {
	for _, c := range []string{
		"git push",
		"cd x && git push -q origin main > push.log 2>&1; echo $?",
		"git -C ../app -c push.default=current push origin HEAD:main",
		"make test && git push --no-verify",
		"bash -lc 'git push'",
		"true && git push",
		"! false && git push",
	} {
		assert.True(t, runsPush(c), c)
	}
	for _, c := range []string{
		"rg 'git push' docs",
		"git push --dry-run origin main",
		"git push -n",
		"git push --help",
		"git log --grep push",
		"git stash push",
		"git commit -m 'then git push'",
		"false && git push",
		"false && make x && git push",
		"true || git push",
	} {
		assert.False(t, runsPush(c), c)
	}
}

// Only what the command can reach counts.
func TestRunsPush_Branches(t *testing.T) {
	for _, c := range []string{
		"if false; then :; else git push; fi",
		"if true; then git push; fi",
		"if ! false; then git push; fi",
		"if make test; then git push; else make fix; fi",
		"if make test; then :; else git push; fi",
		"if false; then :; elif make test; then git push; fi",
		"if false; then :; elif false; then :; else git push; fi",
		"if git push; then echo ok; fi",
		"while ! git push; do sleep 5; done",
		"until git push; do sleep 5; done",
		"for i in 1 2; do git push && break; done",
		"(true && false) || git push",
		"make x && false || git push",
		"[ -f x ] || exit 1; git push",
		`git() { echo "+ git $*"; command git "$@"; }; git push`,
		"() { git push; }", // the next ones are zsh
		"function { git push }",
		"() { echo; }; git push",
	} {
		assert.True(t, runsPush(c), c)
	}
	for _, c := range []string{
		"sleep 6; if false; then git push; fi",
		"if true; then :; else git push; fi",
		"if ! true; then git push; fi",
		"if false; then git push; elif false; then git push; fi",
		"if true; then :; elif make x; then git push; else git push; fi",
		"if false && make x; then git push; fi",
		"while false; do git push; done",
		"until true; do git push; done",
		"{ make x; false; } && git push",
		"make x && false && git push",
		"exit 0; git push",
		"if make x; then exit 1; git push; fi",
		"ship() { git push; }; echo done",
		"ship() { git push; }; sleep 6; printf ship",
		"ship() { git push; }; ship", // calls of a function are not followed
		"function a b { git push }; echo done",
	} {
		assert.False(t, runsPush(c), c)
	}
	assert.False(t, runsDeploy("sleep 6; if false; then make deploy; fi"))
	assert.False(t, runsDeploy("ship() { make deploy; }; sleep 6; echo ship"))
}

func TestRunsMerge(t *testing.T) {
	for _, c := range []string{"gh pr merge", "make test && gh pr merge 5 --squash --delete-branch", "bash -lc 'gh pr merge 5'"} {
		assert.True(t, runsMerge(c), c)
	}
	for _, c := range []string{"gh pr merge --help", "gh pr merge 5 --auto", "gh pr view 5 --json mergedAt", "git merge main", "echo 'gh pr merge'", "false && gh pr merge 5"} {
		assert.False(t, runsMerge(c), c)
	}
}
