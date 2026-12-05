package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
	"hole/core"
)

// enabled is desktop document metadata; the shared core receives only active
// entries and continues to own all transport and session behavior.
func desktopConfigText(text string, activeOnly bool) (string, error) {
	var doc map[string]any
	decoder := yaml.NewDecoder(strings.NewReader(text))
	if err := decoder.Decode(&doc); err != nil {
		return "", err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return "", errors.New("配置必须只包含一个 YAML/JSON 文档")
	}
	for _, role := range []string{"provide", "consume"} {
		items, ok := doc[role].([]any)
		if !ok {
			continue
		}
		next := []any{}
		for _, item := range items {
			entry, ok := item.(map[string]any)
			if !ok {
				next = append(next, item)
				continue
			}
			enabled := true
			if value, exists := entry["enabled"]; exists {
				var valid bool
				enabled, valid = value.(bool)
				if !valid {
					return "", fmt.Errorf("服务 %v 的 enabled 必须是 true 或 false", entry["id"])
				}
			}
			delete(entry, "enabled")
			if enabled || !activeOnly {
				next = append(next, entry)
			}
		}
		doc[role] = next
	}
	data, err := yaml.Marshal(doc)
	return string(data), err
}

func parseDesktopConfig(text string) (core.Config, error) {
	clean, err := desktopConfigText(text, false)
	if err != nil {
		return core.Config{}, err
	}
	return core.ParseConfig([]byte(clean))
}

func (a *desktopApp) resetDraft() {
	a.draftText, a.draftBase, a.draftLoaded = a.configText, a.configText, true
	a.formSource = ""
	a.loadForm()
}

// Rendering may run at the path animation's frame rate. Parse the accepted
// document only when it changes, rather than once per panel and service row.
func (a *desktopApp) configuredView() (core.Config, map[string]bool, error) {
	if a.configCache == nil || a.configCache.text != a.configText {
		cfg, err := parseDesktopConfig(a.configText)
		states := map[string]bool{}
		var doc map[string]any
		if yaml.Unmarshal([]byte(a.configText), &doc) == nil {
			for _, role := range []string{"provide", "consume"} {
				items, _ := doc[role].([]any)
				for _, item := range items {
					if entry, ok := item.(map[string]any); ok {
						states[role+"/"+fmt.Sprint(entry["id"])] = entry["enabled"] != false
					}
				}
			}
		}
		a.configCache = &configViewCache{text: a.configText, config: cfg, enabled: states, err: err}
	}
	return a.configCache.config, a.configCache.enabled, a.configCache.err
}

type configViewCache struct {
	text    string
	config  core.Config
	enabled map[string]bool
	err     error
}

func (a *desktopApp) draftDirty() bool {
	return a.draftLoaded && (a.draftText != a.draftBase || a.form != a.formInitial)
}

func (a *desktopApp) syncDraft() error {
	if !a.draftLoaded {
		a.resetDraft()
	}
	if a.form != a.formInitial {
		text, err := a.formConfig()
		if err != nil {
			return err
		}
		a.draftText = text
		a.formSource, a.formInitial = text, a.form
	}
	return nil
}

func (a *desktopApp) switchSettingsTab(tab int) {
	if err := a.syncDraft(); err != nil {
		a.configError, a.configNoticeKind = err.Error(), "error"
		return
	}
	if tab != 4 {
		if _, err := parseDesktopConfig(a.draftText); err != nil {
			a.configError, a.configNoticeKind = "请先修正高级配置，或撤销修改："+err.Error(), "error"
			return
		}
	}
	a.settingsTab = tab
	a.loadForm()
}

func (a *desktopApp) canEditServices() bool {
	if a.configSaving {
		a.setToast("正在保存配置，请稍候")
		return false
	}
	if a.draftDirty() {
		a.setToast("请先保存或撤销设置中的修改")
		a.page = pageSettings
		return false
	}
	return true
}

// Called on the UI thread. Serialize changes and publish accepted configuration
// only after ApplyConfig succeeds. A disk error never masquerades as success.
func (a *desktopApp) beginSave(text string, done func()) {
	if a.configSaving {
		return
	}
	a.configSaving = true
	a.configError, a.configNoticeKind = "正在保存并应用…", "info"
	a.updateTray()
	save := func() {
		applied, err := a.saveConfig(text)
		update := func() {
			a.configSaving = false
			if applied {
				a.configText = text
				a.configNeedsSave = err != nil
				a.resetDraft()
				if done != nil {
					done()
				}
			}
			if err != nil {
				a.configError, a.configNoticeKind = commandErrorText(err.Error()), "error"
				a.setToast(err.Error())
			} else {
				a.configError, a.configNoticeKind = "已保存，核心已接受配置", "success"
				if a.preview {
					a.configError = "预览模式：仅在本次预览中生效"
				}
				a.setToast(a.configError)
			}
			a.updateTray()
		}
		if a.win != nil && !a.win.IsDestroyed() {
			a.win.Update(update)
		} else {
			update()
		}
	}
	if a.preview {
		save()
	} else {
		go save()
	}
}

func writeConfigFile(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".config-*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.WriteString(text); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
