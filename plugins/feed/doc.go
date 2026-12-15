// Package feed delivers signals into a running mesh from a channel.
//
//	ch := make(chan feed.Message, 8)
//	fm, err := fmesh.New("server", feed.WithChannel(ch))
//	...
//	ch <- feed.PutPayloads("parser", "in", "GET /")
//	_, err = fm.Run(ctx) // delivered before cycle 1
//
// The mesh reads the channel between cycles, before activation, and puts the
// signals of each message on input ports only. A message is a list of
// deliveries that land together, at one cycle boundary, so several ports can
// be fed atomically.
//
// The mesh never waits for the channel: a read takes what is there and the
// cycle runs. The mesh still decides when it stops, so a mesh in which nothing
// activated stops naturally even while the channel is open, and messages sent
// after that stay on the channel. A next Run of the same mesh reads them. A
// mesh outlives quiet spells only while something in it stays busy;
// [WithReadTimeout] only lets each read that finds nothing wait a little.
package feed
