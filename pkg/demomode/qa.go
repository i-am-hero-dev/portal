package demomode

// The second demo account. It exists only in a throwaway app that runs with
// APP_QA_ACCOUNTS: an ordinary member of the demo tenant, so that a walk of the
// app sees what a person sees who does not own the workspace.
const (
	MemberID          = "64656d6f0000000000000002"
	MemberEmail       = "member@demo.iamhero.invalid"
	MemberDisplayName = "Demo member"
)

// Names of the two accounts, as POST /demo?as= and GET /qa/identity spell them.
const (
	AsOwner  = "owner"
	AsMember = "member"
)
