// Command vapid-keygen prints a new VAPID key pair as environment lines.
package main

import (
	"fmt"
	"os"

	"github.com/Drznedaj/gde-je-macker/server/internal/push"
)

func main() {
	k, err := push.GenerateKeys()
	if err != nil {
		fmt.Fprintln(os.Stderr, "vapid-keygen:", err)
		os.Exit(1)
	}
	fmt.Printf("VAPID_PUBLIC_KEY=%s\nVAPID_PRIVATE_KEY=%s\n", k.Public, k.Private)
	fmt.Fprintln(os.Stderr, "Keep VAPID_PRIVATE_KEY secret. Also set VAPID_SUBJECT (an https: or mailto: URL).")
}
