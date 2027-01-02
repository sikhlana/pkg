package fxwiring

import (
	"fmt"
	"slices"
)

// Choose resolves the name chosen under the config key key, such as broadcast.backend, among the names declared for kind,
// which the module passes in. With nothing declared it fails with [ErrNothingDeclared], whatever was chosen. Otherwise it
// returns chosen when it's declared, and the only declared name when chosen is empty; it fails with
// [ErrChoiceRequired] when chosen is empty and several are declared, and with [ErrUndeclared] when chosen isn't
// declared. Each error names the module, key and the declared names, sorted. Choose panics on an invalid kind.
func (w Wiring) Choose(kind, key, chosen string, declared []string) (string, error) {
	checkKind("Choose", kind)

	declared = sortedSet(declared)

	switch {
	case len(declared) == 0:
		return "", fmt.Errorf("%w: %s: no %s is declared for %s", ErrNothingDeclared, w.module, kind, key)
	case slices.Contains(declared, chosen):
		return chosen, nil
	case chosen == "" && len(declared) == 1:
		return declared[0], nil
	case chosen == "":
		return "", fmt.Errorf("%w: %s: %s is unset, and more than one %s is declared; %s", ErrChoiceRequired, w.module,
			key, kind, declaredList(declared))
	default:
		return "", fmt.Errorf("%w: %s: %s %q names no declared %s; %s", ErrUndeclared, w.module, key, chosen, kind,
			declaredList(declared))
	}
}
