package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

const natPunchStart = "worker-rtt-v1"
const natPunchStartTimeout = 15 * time.Second
const natPunchMaxSignalRTT = 10 * time.Second

// The echo travels over the actual signaling WebSocket to the coordinating
// Worker. A fresh nonce binds it and GO to this round/trial; no wall clocks are
// compared. Worker computes (max(RTT_A, RTT_B) - RTT_local) / 2 for each side.
func (p *icePeer) startNATPunch(ctx context.Context, a *iceAttempt, round, trial int) error {
	ctx, cancel := context.WithTimeout(ctx, natPunchStartTimeout)
	defer cancel()
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	token := hex.EncodeToString(nonce[:])
	a.processStep("coordination", "测量 Worker 信令延迟并等待统一启动", round, trial)
	started := time.Now()
	if err := p.sendNATPunch(a, natPunchSignal{Kind: "start_probe", Round: round, Trial: trial, Nonce: token}); err != nil {
		return err
	}
	echo, err := p.waitNATPunchTrial(ctx, a, "start_echo", round, trial)
	if err != nil {
		return err
	}
	rtt := time.Since(started)
	if echo.Nonce != token || rtt > natPunchMaxSignalRTT {
		return errors.New("invalid or expired Worker start echo")
	}
	rttMS := max(int64(1), rtt.Milliseconds())
	if err = p.sendNATPunch(a, natPunchSignal{Kind: "start_ready", Round: round, Trial: trial, Nonce: token, RTTMS: rttMS}); err != nil {
		return err
	}
	goSignal, err := p.waitNATPunchTrial(ctx, a, "go", round, trial)
	if err != nil {
		return err
	}
	if goSignal.Nonce != token || goSignal.DelayMS < 0 || goSignal.DelayMS > natPunchMaxSignalRTT.Milliseconds()/2 {
		return errors.New("invalid Worker start command")
	}
	a.process.record(NATPunchProcessEvent{Kind: "start_scheduled", Title: "Worker 已统一发令，等待启动补偿", Round: round, Trial: trial,
		Detail: fmt.Sprintf("信令 RTT %dms，补偿等待 %dms", rttMS, goSignal.DelayMS)})
	timer := time.NewTimer(time.Duration(goSignal.DelayMS) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		if err := ctx.Err(); err != nil {
			return err
		}
		a.processStep("udp", "启动补偿完成，开始 UDP 探测", round, trial)
		return nil
	}
}
