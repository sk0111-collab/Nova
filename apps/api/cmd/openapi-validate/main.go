// Command openapi-validate validates the OpenAPI document used as the API
// contract. It is run by `make openapi-check` and in CI.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/getkin/kin-openapi/openapi3"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "openapi-validate:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	path := "openapi/openapi.yaml"
	if len(args) > 0 {
		path = args[0]
	}

	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = false

	doc, err := loader.LoadFromFile(path)
	if err != nil {
		return fmt.Errorf("load %s: %w", path, err)
	}
	if err := doc.Validate(context.Background()); err != nil {
		return fmt.Errorf("validate %s: %w", path, err)
	}

	fmt.Printf("openapi: %s is valid\n", path)
	return nil
}
