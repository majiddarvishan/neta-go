package r5

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestKnownSyncDirectRejectionRetainsAdmissionCategory(t *testing.T) {
	c := testConfig()
	c.Workload = "mixed"
	c.Queue = 32
	c.Drain = time.Second
	g, b := testGenerator(t, c)
	sender := funcSender{syncCall: func(context.Context, uint32, []byte) (Reply, error) {
		return Reply{Result: ResultReject}, errors.New("known direct capacity rejection")
	}, async: func(_ context.Context, _ uint32, p []byte, done func(Reply)) (Meta, error) {
		done(Reply{Payload: p})
		return Meta{}, nil
	}}
	if err := g.Run(context.Background(), sender); err != nil {
		t.Fatal(err)
	}
	s := g.Summaries()[0]
	if s.Offered != 10 || s.Accepted != 5 || s.DirectRejects != 5 || s.Completed != 5 || s.UniqueSuccess != 5 || s.Pending != 0 {
		t.Fatal(s)
	}
	rejected := 0
	for _, event := range readEvents(t, g, b) {
		if event.Kind == KindAdmission && event.Result == ResultReject {
			rejected++
			if event.Aux != 0 {
				t.Fatal("known rejection made ambiguous")
			}
		}
	}
	if rejected != 5 {
		t.Fatal(rejected)
	}
}

func TestMalformedPayloadUsesUnidentifiableDiagnosticNotRequestZero(t *testing.T) {
	g, b := testGenerator(t, testConfig())
	for _, payload := range [][]byte{nil, []byte("wrong-length"), make([]byte, 1024)} {
		g.Handle(Meta{Connection: 7, Sequence: 9}, payload, func([]byte) error { t.Error("replied to malformed input"); return nil })
	}
	for _, event := range readEvents(t, g, b) {
		if event.Kind != KindMalformed || event.Result != ResultWrong || event.ID != ^uint64(0) || event.Session != ^uint32(0) || event.Phase != 0 || event.Direction != 255 || event.Connection != 7 || event.Sequence != 9 {
			t.Fatal(event)
		}
	}
}

func TestSenderEntryStampSurvivesAdapterAndRecorderDelay(t *testing.T) {
	c := testConfig()
	c.Duration = time.Millisecond
	c.Workload = "mixed"
	c.Queue = 8
	g, b := testGenerator(t, c)
	entry := Stamp{MonoNS: 1234, WallNS: 1700000000000001234}
	sender := funcSender{syncCall: func(_ context.Context, _ uint32, p []byte) (Reply, error) {
		g.Clock.(*testClock).advance(9000)
		return Reply{Payload: p, Entry: entry}, nil
	}}
	if err := g.Run(context.Background(), sender); err != nil {
		t.Fatal(err)
	}
	for _, event := range readEvents(t, g, b) {
		if event.Kind == KindCompletion && (event.MonoNS != entry.MonoNS || event.WallNS != entry.WallNS) {
			t.Fatal("lost true return stamp", event)
		}
	}
}
