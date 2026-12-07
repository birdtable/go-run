package redact_test

import (
	"fmt"

	"github.com/birdtable/go-run/redact"
)

func ExampleSet() {
	secrets := redact.NewSet(0)
	if err := secrets.Add("correct-horse-battery"); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(secrets.String("logged in with correct-horse-battery"))
	fmt.Println(secrets.String("logged in with CORRECT-HORSE-BATTERY"))
	// Output:
	// logged in with ***
	// logged in with ***
}
