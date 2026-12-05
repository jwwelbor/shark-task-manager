// Command check reconciles the B117 assertion inventory with recorded witnesses.
//
// Usage: check <inventory.json> <witnesses.jsonl> <expected-identity>
// The first witness line is "identity=<value>" written by the runner script.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
)

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: check <inventory.json> <witnesses.jsonl> <expected-identity>")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("B117 witness inventory satisfied")
}

func run(inventoryPath, witnessPath, expected string) error {
	raw, err := os.ReadFile(inventoryPath)
	if err != nil {
		return err
	}
	var inventory []b117witness.Entry
	if err := json.Unmarshal(raw, &inventory); err != nil {
		return fmt.Errorf("inventory: %w", err)
	}
	file, err := os.Open(witnessPath)
	if err != nil {
		return err
	}
	defer file.Close()
	var identity string
	var lines []b117witness.Line
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		text := scanner.Text()
		if value, ok := strings.CutPrefix(text, "identity="); ok {
			identity = value
			continue
		}
		var line b117witness.Line
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			return fmt.Errorf("witness line %q: %w", text, err)
		}
		lines = append(lines, line)
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return b117witness.Check(inventory, identity, expected, lines)
}
