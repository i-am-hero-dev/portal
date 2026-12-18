package model

// AddCommit records a commit once per (repo, sha); a later sighting on the
// default branch upgrades OnDefault. The oldest commits drop past MaxCommits.
func (d *Delivery) AddCommit(c Commit) {
	for i := range d.Commits {
		if d.Commits[i].Repo == c.Repo && d.Commits[i].SHA == c.SHA {
			d.Commits[i].OnDefault = d.Commits[i].OnDefault || c.OnDefault
			return
		}
	}
	d.Commits = append(d.Commits, c)
	if n := len(d.Commits); n > MaxCommits {
		d.Commits = d.Commits[n-MaxCommits:]
	}
}

// SetBranch records or moves a branch head.
func (d *Delivery) SetBranch(b Branch) {
	for i := range d.Branches {
		if d.Branches[i].Repo == b.Repo && d.Branches[i].Name == b.Name {
			d.Branches[i] = b
			return
		}
	}
	d.Branches = append(d.Branches, b)
}

// SetPR records or updates a pull request by (repo, number).
func (d *Delivery) SetPR(p *PR) {
	for i := range d.PRs {
		if d.PRs[i].Repo == p.Repo && d.PRs[i].Number == p.Number {
			d.PRs[i] = *p
			return
		}
	}
	d.PRs = append(d.PRs, *p)
}

// SetDeploy records the latest release to an environment (one entry per env)
// and reports whether anything changed. The same sha again (a repeated marker
// run) keeps the first time, so "live since" does not drift.
func (d *Delivery) SetDeploy(dep Deploy) bool {
	for i := range d.Deploys {
		if d.Deploys[i].Env == dep.Env {
			if d.Deploys[i].SHA == dep.SHA {
				return false
			}
			d.Deploys[i] = dep
			return true
		}
	}
	d.Deploys = append(d.Deploys, dep)
	return true
}

// HasCommit reports whether the record holds a commit whose sha starts with
// sha (deploy markers may send short shas).
func (d *Delivery) HasCommit(sha string) bool {
	for i := range d.Commits {
		if sha != "" && len(sha) <= len(d.Commits[i].SHA) && d.Commits[i].SHA[:len(sha)] == sha {
			return true
		}
	}
	return false
}
