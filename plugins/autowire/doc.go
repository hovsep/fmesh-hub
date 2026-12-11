// Package autowire provides [Autowire], a mesh plugin that pipes components
// together by naming convention instead of by hand.
//
// [Broadcast], [BroadcastAs] and [Prefixed] are the ready-made conventions;
// set [Autowire.InputNameFor] to a rule of your own. Wiring happens as each component
// arrives and goes in both directions, so the order of AddComponents does not
// matter.
package autowire
