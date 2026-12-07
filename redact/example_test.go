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
	fmt.Println(secrets.String("password: correct-horse-battery"))
	fmt.Println(secrets.String("PASSWORD: CORRECT-HORSE-BATTERY"))
	// Output:
	// password: ***
	// PASSWORD: ***
}
