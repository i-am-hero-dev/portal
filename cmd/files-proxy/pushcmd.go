package main

import (
	"flag"
	"fmt"
	"path/filepath"
	"time"

	"iamhero.dev/internal/vaultfiles/push"
)

// grantsFile is where the push grants live: next to the state file, so the
// serving process and the push-grant command find the same file.
func grantsFile(stateFile string) string {
	return env("FILES_PUSH_GRANTS", filepath.Join(filepath.Dir(stateFile), "push-grants.json"))
}

// pushGrant opens a pairing for one target folder and prints the one-time
// code the source machine trades for its push token.
func pushGrant(args []string) error {
	fs := flag.NewFlagSet("push-grant", flag.ExitOnError)
	as := fs.String("as", "", "target folder inside the vault, e.g. work")
	state := fs.String("state", defaultState(), "state file (the grants file lives next to it)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	code, err := push.OpenStore(grantsFile(*state)).NewCode(*as, time.Now())
	if err != nil {
		return err
	}
	fmt.Printf("pairing code for %q (valid %d minutes, works once):\n\n  %s\n\n", *as, int(push.CodeTTL.Minutes()), code)
	fmt.Println("On the source machine: files-proxy push enroll <code> --to https://<this proxy>")
	fmt.Println("The proxy must run with --push for the code to be accepted.")
	return nil
}

// pushRevoke removes a target's grant: its token stops working at once. The
// files already mirrored stay.
func pushRevoke(args []string) error {
	fs := flag.NewFlagSet("push-revoke", flag.ExitOnError)
	as := fs.String("as", "", "target folder whose grant to remove")
	state := fs.String("state", defaultState(), "state file (the grants file lives next to it)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := push.OpenStore(grantsFile(*state)).Revoke(*as); err != nil {
		return err
	}
	fmt.Printf("grant %q revoked; the files already mirrored stay\n", *as)
	return nil
}
