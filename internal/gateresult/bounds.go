package gateresult

import (
	"fmt"
	"strconv"
)

type textField struct {
	name, value string
	max         int
}

// boundedFields checks required text fields in order and returns the first failure.
func boundedFields(prefix string, fields ...textField) error {
	for _, field := range fields {
		if err := boundedText(prefix+"."+field.name, field.value, 1, field.max); err != nil {
			return err
		}
	}
	return nil
}

func optionalText(field, value string, max int) error {
	if value == "" {
		return nil
	}
	return boundedText(field, value, 1, max)
}

func boundCollection(field string, n int) error {
	if n > MaxCollectionItems {
		return newValidationError(field, ErrorClassBounds, "must contain at most "+strconv.Itoa(MaxCollectionItems)+" entries")
	}
	return nil
}

// boundedList bounds a collection of required strings.
func boundedList(field string, values []string, max int) error {
	if err := boundCollection(field, len(values)); err != nil {
		return err
	}
	for i, value := range values {
		if err := boundedText(fmt.Sprintf("%s[%d]", field, i), value, 1, max); err != nil {
			return err
		}
	}
	return nil
}

// boundedItems bounds a collection and validates each entry in order.
func boundedItems[T any](field string, items []T, check func(int, T) error) error {
	if err := boundCollection(field, len(items)); err != nil {
		return err
	}
	for i, item := range items {
		if err := check(i, item); err != nil {
			return err
		}
	}
	return nil
}

// uniqueItems is boundedItems for entries that must also have distinct keys.
func uniqueItems[T any, K comparable](field string, items []T, check func(int, T) error, key func(T) K, duplicate string) error {
	seen := make(map[K]struct{}, len(items))
	return boundedItems(field, items, func(i int, item T) error {
		if err := check(i, item); err != nil {
			return err
		}
		k := key(item)
		if _, exists := seen[k]; exists {
			return newValidationError(field, ErrorClassDuplicate, duplicate)
		}
		seen[k] = struct{}{}
		return nil
	})
}
