package desktop

import (
	"fmt"
	"sort"
	"strings"
)

func (s *app) productionProgressCurrent(state *productionUIState, v *productionView, request *productionWorker) bool {
	if !s.productionAvailable() || state == nil || s.releaseUnit.state.production != state || v == nil || request == nil || !v.Busy || v.request != request {
		return false
	}
	i := request.identity
	if state.jobs.Closed() || state.views[productionKey(i.Selection)] != v {
		return false
	}
	if request.build != nil {
		return request.build.Current(s.productionBuildScope(v))
	}
	return v.Generation == i.Generation &&
		v.Selection == i.Selection && v.BatchID == i.BatchID && v.Preview == request.preview && v.Branch == i.Branch &&
		s.snapshot.Home == i.Home && s.currentProductionScope() == i.ConfigScope
}

// Use the shared native toast viewport so progress never participates in the
// page's layout. Each cancel action owns one request, even across navigation.
func (s *app) renderProductionProgressNotifications() {
	const prefix = "production-progress-"
	active := make(map[string]bool)
	if state := s.releaseUnit.state.production; state != nil {
		keys := make([]string, 0, len(state.views))
		for key, view := range state.views {
			if view != nil && s.productionProgressCurrent(state, view, view.request) && !view.request.silentProgress {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			view := state.views[key]
			request := view.request
			title := s.productionSection(view, nil, view.ActiveStep).Activity
			if s.page != "production" || key != state.selected || len(keys) > 1 {
				name := view.Selection.ServiceID
				for _, choice := range state.choices {
					if choice.ID == view.Selection.ServiceID {
						name = choice.Name
						break
					}
				}
				title = name + "：" + title
			}
			scope := fmt.Sprintf("%s%p", prefix, view)
			active[scope] = true
			s.operationNotifications.progress(scope, title, fmt.Sprintf("%p", request), "取消", func() {
				if s.productionProgressCurrent(state, view, request) {
					request.cancel()
				}
			})
		}
	}
	for scope := range s.operationNotifications.shown {
		if strings.HasPrefix(scope, prefix) && !active[scope] {
			s.operationNotifications.progress(scope, "", "", "", nil)
		}
	}
}
