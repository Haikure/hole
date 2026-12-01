package main

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
	"hole/core"
)

type serviceUndo struct{ before, after string }

func serviceEnabled(text, role, id string) bool {
	var doc map[string]any
	if yaml.Unmarshal([]byte(text), &doc) != nil {
		return true
	}
	items, _ := doc[role].([]any)
	for _, item := range items {
		if entry, ok := item.(map[string]any); ok && entry["id"] == id {
			return entry["enabled"] != false
		}
	}
	return true
}

func setServiceEnabled(text, role, id string, enabled bool) (string, error) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return "", err
	}
	items, _ := doc[role].([]any)
	for _, item := range items {
		if entry, ok := item.(map[string]any); ok && entry["id"] == id {
			entry["enabled"] = enabled
			data, err := yaml.Marshal(doc)
			return string(data), err
		}
	}
	return "", fmt.Errorf("服务 %s 已不存在", id)
}

func (a *desktopApp) toggleService(m core.MappingSnapshot) {
	if !a.canEditServices() {
		return
	}
	enabled := !serviceEnabled(a.configText, m.Role, m.ID)
	action := func() {
		if !a.canEditServices() {
			return
		}
		text, err := setServiceEnabled(a.configText, m.Role, m.ID, enabled)
		if err != nil {
			a.setToast(err.Error())
			return
		}
		a.beginSave(text, nil)
	}
	if !enabled && m.TCPSessions+m.UDPSessions > 0 {
		a.confirm("停用服务 "+m.ID, "停用将关闭此服务的活动会话，配置会保留，可随时重新启用。", action)
	} else {
		action()
	}
}

func (a *desktopApp) undoServiceRemoval() {
	if !a.canEditServices() || a.undoService == nil {
		return
	}
	undo := a.undoService
	if a.configText != undo.after {
		a.setToast("配置已发生变化，无法撤销此前的删除")
		return
	}
	a.beginSave(undo.before, func() { a.undoService = nil })
}

func (a *desktopApp) matchingServices(items []core.MappingSnapshot) []core.MappingSnapshot {
	query := strings.ToLower(strings.TrimSpace(a.servicesQuery))
	var matches []core.MappingSnapshot
	for _, m := range items {
		if a.servicesRole == "提供服务" && m.Role != "provide" || a.servicesRole == "访问服务" && m.Role != "consume" {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(m.ID+" "+m.Endpoint+" "+m.Peer+" "+m.Protocol), query) {
			continue
		}
		matches = append(matches, m)
	}
	return matches
}
