package core

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/pion/stun/v4"
	"hole/core/natprobe"
)

const natPunchCalibration = "barrier-v1"
const maxPunchCalibrations = 3
const natPunchSignalGrace = 5 * time.Second

type punchCalibrationPlans struct {
	local, remote *natPunchPlan
}

// Resolve before the calibration barrier: slow DNS must not age the peer's
// mapping. Keep lookups on the pinned platform, bounded and IPv4-only.
func punchSTUNServers(ctx context.Context, platform Platform, urls []string, previous string) ([]*net.UDPAddr, error) {
	resolve := platform.ResolveUDP
	if ipv4, ok := platform.(interface {
		ResolveUDP4(context.Context, string) (*net.UDPAddr, error)
	}); ok {
		resolve = ipv4.ResolveUDP4
	}
	urls = urls[:min(len(urls), natprobe.MaxServers)]
	addresses := make([]*net.UDPAddr, len(urls))
	var wg sync.WaitGroup
	for i, raw := range urls {
		wg.Go(func() {
			u, err := stun.ParseURI(raw)
			if err != nil || u.Scheme != stun.SchemeTypeSTUN || u.Proto != stun.ProtoTypeUDP {
				return
			}
			lookup, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			address, err := resolve(lookup, net.JoinHostPort(u.Host, strconv.Itoa(u.Port)))
			if err == nil && address != nil && address.IP.To4() != nil && !address.IP.IsUnspecified() && !address.IP.IsMulticast() && address.Port > 0 && address.Port <= 65535 {
				addresses[i] = address
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	servers := make([]*net.UDPAddr, 0, len(addresses))
	for _, address := range addresses {
		if address != nil && !seen[address.String()] {
			seen[address.String()] = true
			servers = append(servers, address)
		}
	}
	if len(servers) == 0 {
		return nil, errors.New("no IPv4 STUN for calibration")
	}
	rand.Shuffle(len(servers), func(i, j int) { servers[i], servers[j] = servers[j], servers[i] })
	// Prefer a different server IP, then a different port on the same IP. DNS
	// aliases must not turn apparent server rotation into the same endpoint.
	previousIP, _, _ := net.SplitHostPort(previous)
	rank := func(a *net.UDPAddr) int {
		if a.String() == previous {
			return 2
		}
		if a.IP.String() == previousIP {
			return 1
		}
		return 0
	}
	sort.SliceStable(servers, func(i, j int) bool { return rank(servers[i]) < rank(servers[j]) })
	return servers, nil
}

// A failed Binding uses another server and a fresh calibration socket. With
// barrier-v1 both peers discard the previous calibration, even if one Binding
// succeeded. Business sockets that have never sent remain prebound; cone/next
// replace the socket they will also use for punching. All ports stay reserved
// by predictNATPunch until the entire prediction ends.
func (p *icePeer) calibrateNATPunch(ctx context.Context, a *iceAttempt, s *natPunchSession, round int, servers []*net.UDPAddr, sockets []net.PacketConn, open func() (net.PacketConn, error), previous *string, diagnostic *NATPunchDiagnostic) (*punchCalibrationPlans, error) {
	synchronized := a.ready.PunchCalibration == natPunchCalibration
	retained := round > 3 && s.conePoolPlan != nil && natGroup(s.local) == "cone"
	separate := s.mode == "fixed" || s.mode == "single" && natGroup(s.local) == "symmetric" || s.mode == "pool" && natGroup(s.local) != "cone"
	var lastErr error
	failed := map[string]bool{}
	next := 0
	for trial := 1; trial <= maxPunchCalibrations; trial++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var server *net.UDPAddr
		for range len(servers) {
			candidate := servers[next%len(servers)]
			next++
			if !failed[candidate.String()] {
				server = candidate
				break
			}
		}
		if server == nil && !retained {
			return nil, fmt.Errorf("calibration STUN servers exhausted: %w", lastErr)
		}
		calibrator := sockets[0]
		if !retained && (separate || trial > 1) {
			var err error
			calibrator, err = open()
			if err != nil {
				return nil, err
			}
			if !separate {
				sockets[0] = calibrator
			}
		}
		if synchronized {
			diagnostic.Stage = "calibration_wait"
			a.processStep("calibration_wait", "等待双方同序号校准准备完成", round, trial)
			if err := p.sendNATPunch(a, natPunchSignal{Kind: "calibrate", Round: round, Trial: trial}); err != nil {
				return nil, err
			}
			if _, err := p.waitNATPunchTrial(ctx, a, "calibrate", round, trial); err != nil {
				return nil, err
			}
		}
		diagnostic.Stage = "calibration"
		diagnostic.CalibrationAttempts = trial
		diagnostic.MappedAddress = ""
		if retained {
			a.process.socket(calibrator, "business", round, trial)
			a.processStep("calibration_wait", "复用第三轮 socket 与映射端口，等待对端校准", round, trial)
		} else {
			a.process.socket(calibrator, "calibration", round, trial)
			a.processStep("calibration", "执行本轮 STUN 映射校准", round, trial)
		}
		var sample natprobe.Sample
		var err error
		if !retained {
			diagnostic.STUNServer, *previous = server.String(), server.String()
			sample, err = natprobe.Binding(ctx, a.process.probeConn(calibrator, round, trial), server, 0, 3*time.Second)
		}
		var plan *natPunchPlan
		result := "ok"
		if retained {
			copy := *s.conePoolPlan
			plan = &copy
		} else if err != nil {
			failed[server.String()] = true
			lastErr, result = err, "retry"
			if len(failed) == len(servers) {
				result = "exhausted"
			}
		} else {
			diagnostic.MappedAddress = sample.Mapped.String()
			plan, err = makeNATPunchPlan(sample.Mapped, s.local, s.mode, len(sockets), s.config.ScanWidth)
			if a.cache != nil {
				a.cache.rememberExit(sample.Mapped.Addr().String())
				if s.local.CacheUntil != 0 && s.local.NoPAT == "suspected" && natGroup(s.local) == "cone" {
					if addr, ok := calibrator.LocalAddr().(*net.UDPAddr); ok && addr.Port != int(sample.Mapped.Port()) {
						plan, err = nil, errNATPunchModel
					}
				}
			}
			if err != nil {
				lastErr, result = err, "exhausted"
				if errors.Is(err, errNATPunchModel) {
					result = "refresh"
				}
			}
		}
		if a.diagnostics != nil {
			message := fmt.Sprintf("round=%d trial=%d mode=%s result=%s local=%s stun=%q mapped=%q model_ip=%q last_mapping_port=%d port_step=%d allocation_scope=%q predictability=%q ip_evidence=%+v plan=%+v retained=%t",
				round, trial, s.mode, result, calibrator.LocalAddr(), diagnostic.STUNServer, diagnostic.MappedAddress,
				s.local.PublicIP, s.local.LastMappingPort, s.local.PortStep, s.local.AllocationScope, s.local.Predictability, s.local.IPEvidence, plan, retained)
			if err != nil {
				message += fmt.Sprintf(" reason=%q", err.Error())
			}
			a.diagnostics.log("calibration_local", "nat_punch", message)
		}
		peerResult := "ok"
		var remotePlan *natPunchPlan
		if synchronized {
			if err := p.sendNATPunch(a, natPunchSignal{Kind: "calibrated", Round: round, Trial: trial, Result: result, Mode: s.mode, Plan: plan}); err != nil {
				return nil, err
			}
			peer, err := p.waitNATPunchTrial(ctx, a, "calibrated", round, trial)
			if err != nil {
				return nil, err
			}
			peerResult = peer.Result
			remotePlan = peer.Plan
			if a.diagnostics != nil {
				message := fmt.Sprintf("round=%d trial=%d mode=%s result=%s model_ip=%q plan=%+v", round, trial, peer.Mode, peerResult, s.remote.PublicIP, remotePlan)
				if remotePlan != nil {
					message += fmt.Sprintf(" mapped=%s:%d", remotePlan.IP, remotePlan.Port)
				} else {
					message += " mapped=unreported reason=unreported"
				}
				a.diagnostics.log("calibration_peer", "nat_punch", message)
			}
			if peer.Mode != s.mode || peerResult == "ok" && remotePlan == nil {
				return nil, errors.New("invalid peer calibration plan")
			}
			if peerResult != "ok" && peerResult != "retry" && peerResult != "refresh" && peerResult != "exhausted" {
				return nil, errors.New("invalid peer calibration result")
			}
			if a.cache != nil {
				if result == "ok" && !retained {
					observeCalibration(&s.local, plan)
				}
				if peerResult == "ok" && (round <= 3 || natGroup(s.remote) != "cone") {
					observeCalibration(&s.remote, remotePlan)
				}
				a.process.models(round, s.mode, s.local, s.remote)
			}
		}
		if result == "refresh" {
			return nil, fmt.Errorf("local calibration requires model refresh: %w", lastErr)
		}
		if peerResult == "refresh" {
			return nil, fmt.Errorf("%w: peer calibration requested model refresh", errNATPunchModel)
		}
		if result == "exhausted" || peerResult == "exhausted" {
			if result == "exhausted" {
				return nil, fmt.Errorf("calibration exhausted: %w", lastErr)
			}
			return nil, errors.New("peer calibration exhausted")
		}
		if result == "ok" && peerResult == "ok" {
			return &punchCalibrationPlans{local: plan, remote: remotePlan}, nil
		}
		if result == "ok" {
			lastErr = errors.New("peer Binding failed")
		}
	}
	return nil, fmt.Errorf("calibration retries exhausted: %w", lastErr)
}
