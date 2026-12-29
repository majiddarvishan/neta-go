package phase2_test

import (
	"encoding/binary"
	"fmt"
	"testing"

	neta "github.com/majiddarvishan/neta-go"
)

// A single application loop owns the table and processes both arrivals and
// worker results. The table is scoped to one ConnectionID, not a SystemID.
type latestReplies map[uint32]*replyJob

type replyJob struct {
	sequence uint32
	send     func([]byte) error
}

func (latest latestReplies) start(sequence uint32, send func([]byte) error) *replyJob {
	job := &replyJob{sequence, send}
	latest[sequence] = job
	return job
}

func (latest latestReplies) finish(job *replyJob, result string) (bool, error) {
	if latest[job.sequence] != job {
		return false, nil
	}
	delete(latest, job.sequence)
	err := job.send([]byte(result))
	return err == nil, err
}

func Example_discardStaleResult() {
	latest := make(latestReplies)
	reply := func(payload []byte) error {
		fmt.Println("reply:", string(payload))
		return nil
	}
	a := latest.start(42, reply)
	b := latest.start(42, reply)
	sent, err := latest.finish(a, "A")
	if err != nil {
		panic(err)
	}
	fmt.Println("A discarded:", !sent)
	if _, err := latest.finish(b, "B"); err != nil {
		panic(err)
	}
	// Output:
	// A discarded: true
	// reply: B
}

func TestD036DiscardStaleResponseOnWire(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, version := range []neta.ProtocolVersion{neta.ProtocolV1, neta.ProtocolV2} {
			for _, route := range []string{"reply", "token"} {
				t.Run(fmt.Sprintf("%s/V%d/%s", role, version, route), func(t *testing.T) {
					checkStaleResponse(t, role, version, route)
				})
			}
		}
	}
}

func checkStaleResponse(t *testing.T, role string, version neta.ProtocolVersion, route string) {
	requests := make(chan neta.IncomingRequest, 2)
	endpoint := newMessageEndpoint(t, role, version, neta.SessionConfig{}, neta.OwnerLimits{}, neta.Handlers{
		OnRequest: func(req neta.IncomingRequest) { requests <- req },
	})
	peer, conn := endpoint.connectRaw(t)
	latest := make(latestReplies)
	start := func(label string) *replyJob {
		t.Helper()
		messageWrite(t, peer, 0x02, 42, []byte(label))
		req := configReceive(t, requests)
		if req.Conn.Info().ID != conn.Info().ID || req.Sequence != 42 || string(req.Payload) != label {
			t.Fatalf("wrong request: %d %q", req.Sequence, req.Payload)
		}
		if route == "token" {
			token := req.ResponseToken()
			return latest.start(req.Sequence, func(body []byte) error { return endpoint.respond(token, body) })
		}
		reply := req.Reply
		return latest.start(req.Sequence, func(body []byte) error { return reply(body, neta.StatusOK) })
	}
	a := start("A")
	b := start("B")
	if sent, err := latest.finish(a, "A"); sent || err != nil {
		t.Fatalf("application did not discard A: sent=%t err=%v", sent, err)
	}
	if sent, err := latest.finish(b, "B"); !sent || err != nil || len(latest) != 0 {
		t.Fatalf("B: sent=%t err=%v pending=%d", sent, err, len(latest))
	}
	// A normal FIFO frame cannot overtake another queued response.
	if err := conn.SendOneWay([]byte("barrier")); err != nil {
		t.Fatal(err)
	}
	messageWantFrame(t, messageRead(t, peer), 0x82, 0, 42, []byte("B"))
	marker := messageRead(t, peer)
	messageWantFrame(t, marker, 0x02, 0, binary.BigEndian.Uint32(marker[6:10]), []byte("barrier"))
	messageWaitStats(t, conn.Stats, messageResourcesEmpty)
}
