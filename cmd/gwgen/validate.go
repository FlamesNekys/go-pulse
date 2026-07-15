package main

import (
	"fmt"
	"sort"
	"strings"
)

// ValidateOperationIDs гарантирует уникальность и заполненность operationId.
// Это защита от рассинхрона маршрутов гейтвея и OpenAPI-спеки на этапе сборки.
func ValidateOperationIDs(routes []RouteSpec) error {
	byID := make(map[string][]string, len(routes))
	var missing []string

	for _, r := range routes {
		loc := fmt.Sprintf("%s %s", r.Method, r.Path)
		if strings.TrimSpace(r.OperationID) == "" {
			missing = append(missing, loc)
			continue
		}
		byID[r.OperationID] = append(byID[r.OperationID], loc)
	}

	var problems []string
	for _, loc := range missing {
		problems = append(problems, fmt.Sprintf("отсутствует operationId: %s", loc))
	}
	for id, locs := range byID {
		if len(locs) > 1 {
			problems = append(problems, fmt.Sprintf("дублированный operationId %q используется в: %s", id, strings.Join(locs, ", ")))
		}
	}

	if len(problems) > 0 {
		sort.Strings(problems)
		return fmt.Errorf("валидация OpenAPI не пройдена:\n- %s", strings.Join(problems, "\n- "))
	}
	return nil
}
