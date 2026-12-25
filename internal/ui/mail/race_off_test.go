//go:build !race

package mail

// raceEnabled is true when the test binary runs under the race detector, which
// makes every frame several times slower than the budget measures.
const raceEnabled = false
