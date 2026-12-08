// Command pushkeys prints a new VAPID key pair for Web Push (HERO-235), as
// the three env lines the hub and the waiter read. Run it once per
// environment and keep the private key in the ansible vault, not in git.
package main

import (
	"fmt"
	"os"

	webpush "github.com/SherClockHolmes/webpush-go"
)

func main() {
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		fmt.Fprintln(os.Stderr, "generate VAPID keys:", err)
		os.Exit(1)
	}
	fmt.Printf("PUSH_VAPID_PUBLIC_KEY=%s\nPUSH_VAPID_PRIVATE_KEY=%s\nPUSH_SUBJECT=mailto:you@example.com\n", pub, priv)
}
