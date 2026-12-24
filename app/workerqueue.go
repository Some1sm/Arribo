package main

// How the worker takes its messages: heartbeats and shutdown at once, history
// questions and live questions from two queues, so that neither waits for the
// other.

import "context"

const workerQueueSlots = 32

// heavyReads leaves half of the database's connections to the short questions
// while the long ones (the incidents of a week take seconds) wait their turn.
var heavyReads = make(chan struct{}, historyDBReadMaxOpenConns/2)

func takeHeavyRead(ctx context.Context) error {
	select {
	case heavyReads <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// isLiveOp tells a question for the operator's server from one for the history.
func isLiveOp(op string) bool {
	return op == "getMataroStopArrivals" || op == "getMataroLiveVehicles" || op == "getMataroAvisos"
}

// dispatch routes control messages (PING, SHUTDOWN) outside the queues of
// DB_REQUEST so database bursts cannot stall heartbeats or shutdown.
func (k *Worker) dispatch() {
	history, live := newMsgQueue[workerMsg](), newMsgQueue[workerMsg]()
	done, historyDone, liveDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	stop := make(chan struct{})
	k.dbQueueDone = done
	defer history.close()
	defer live.close()
	go func() {
		defer close(done)
		<-historyDone
		<-liveDone
	}()
	go k.serveQueue(history, stop, historyDone)
	go k.serveQueue(live, stop, liveDone)
	for {
		m, ok := k.inbox.pop()
		if !ok {
			return
		}
		switch m.typ {
		case "SHUTDOWN":
			k.shuttingDown.Store(true)
			if k.db != nil {
				k.db.cancelReadsAndMaintenance()
			}
			close(stop)
			history.close()
			live.close()
			go k.runMessage(m)
			return
		case "PING":
			go k.runMessage(m)
		default:
			if isLiveOp(m.op) {
				live.push(m)
			} else {
				history.push(m)
			}
		}
	}
}

// serveQueue answers one queue's messages, a bounded number at a time, until it
// closes; those left at shutdown are refused.
func (k *Worker) serveQueue(queue *msgQueue[workerMsg], stop, done chan struct{}) {
	defer close(done)
	reject := func(m workerMsg) {
		if m.typ == "DB_REQUEST" && m.requestID != 0 {
			k.out(serverMsg{typ: "DB_RESPONSE", requestID: m.requestID, ok: false, errMsg: "worker shutting down"})
		}
	}
	slots := make(chan struct{}, workerQueueSlots)
	for {
		m, ok := queue.pop()
		if !ok {
			return
		}
		if k.shuttingDown.Load() {
			reject(m)
			continue
		}
		select {
		case slots <- struct{}{}:
		case <-stop:
			reject(m)
			continue
		}
		if k.shuttingDown.Load() {
			<-slots
			reject(m)
			continue
		}
		k.handlerWG.Add(1)
		k.w.mu.Lock()
		go func() {
			defer k.handlerWG.Done()
			defer func() { <-slots }()
			k.runMessageLocked(m)
		}()
	}
}
