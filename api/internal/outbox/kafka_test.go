package outbox

import (
	"context"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
)

// Spec 012 R6 (b), (d): the batch's timeout and a shutdown end Publish even
// when the broker goes away after the client has published to it, so the
// relay can count the attempt and back off.
func TestRelay_R6_PublishStopsWhenBrokerDrops(t *testing.T) {
	for name, end := range map[string]func() (context.Context, context.CancelFunc){
		"timeout": func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), time.Second)
		},
		"shutdown": func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(time.Second, cancel)
			return ctx, cancel
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			topic := "drop-" + uniq()
			cluster := newCluster(t, kfake.SeedTopics(TopicPartitions, topic))
			logger, _ := newLogger()
			pub := newPublisher(t, cluster.ListenAddrs(), topic, logger)
			msgs := []Message{{Key: "1", Value: []byte("{}")}}
			if err := pub.Publish(context.Background(), msgs); err != nil {
				t.Fatalf("publish while the broker is up: %v", err)
			}
			cluster.Close()

			ctx, cancel := end()
			defer cancel()
			start := time.Now()
			done := make(chan error, 1)
			go func() { done <- pub.Publish(ctx, msgs) }()
			select {
			case err := <-done:
				if err == nil {
					t.Error("Publish returned nil with no broker")
				}
				t.Logf("returned after %s: %v", time.Since(start), err)
			case <-time.After(15 * time.Second):
				t.Fatal("Publish still blocked 14 seconds after its context ended")
			}
		})
	}
}
