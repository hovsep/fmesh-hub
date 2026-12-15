package feed_test

import (
	"context"
	"fmt"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-hub/plugins/feed"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

func ExampleWithChannel() {
	ch := make(chan feed.Message, 2)
	fm, err := fmesh.New("auth", feed.WithChannel(ch))
	if err != nil {
		panic(err)
	}
	check, err := component.New("check",
		component.WithInputs("token", "request"),
		component.WithActivationFunc(func(_ context.Context, this *component.Component) error {
			fmt.Println(this.InputByName("token").Signals().First().Payload(),
				this.InputByName("request").Signals().First().Payload())
			return nil
		}))
	if err != nil {
		panic(err)
	}
	if err := fm.AddComponents(check); err != nil {
		panic(err)
	}

	// Both ports are fed at the same cycle boundary.
	ch <- feed.Message{
		{Component: "check", Port: "token", Signals: signal.NewGroup("t-42")},
		{Component: "check", Port: "request", Signals: signal.NewGroup("GET /")},
	}
	if _, err := fm.Run(context.Background()); err != nil {
		panic(err)
	}
	// Output: t-42 GET /
}
