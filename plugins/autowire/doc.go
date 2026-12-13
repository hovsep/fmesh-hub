// Package autowire pipes F-Mesh components together by naming convention
// instead of by hand.
//
// Each convention is a mesh option: [WithBroadcast], [WithBroadcastAs] and
// [WithPrefixed] are ready-made, [WithRule] takes a rule of your own. Wiring
// happens as each component arrives and goes in both directions, so the order
// of AddComponents does not matter.
//
//	fm, err := fmesh.New("mesh", autowire.WithBroadcast("time"))
package autowire
