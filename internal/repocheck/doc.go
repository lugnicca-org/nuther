// Package repocheck holds repository-wide source checks. It has no runtime
// code: its tests read the module's Go sources and fail on patterns that
// compile fine but should not land.
package repocheck
