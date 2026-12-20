package desktop

import (
	"github.com/egoist/mygo/ui"
)

// Only the production page and its dialogs subscribe to controller results.
// Input signals and scroll positions are owned separately from those results.
type productionPresentation struct {
	changed *ui.Signal[uint64]
	query   *ui.Signal[string]
	tab     *ui.Signal[int]
	scroll  *ui.ScrollState
}

func (s *app) productionPresentationState() *productionPresentation {
	state := s.ensureProduction()
	if state.presentation == nil {
		state.presentation = &productionPresentation{
			changed: ui.NewSignal(uint64(0)),
			query:   ui.NewSignal(*s.input("production-service-query", "")),
			tab:     ui.NewSignal(state.serviceListTab),
			scroll:  ui.NewScrollState(),
		}
	}
	return state.presentation
}

func (s *app) publishProductionPresentation() {
	defer s.publishGenbuReadDialogs()
	state := s.releaseUnit.state.production
	if state == nil || state.presentation == nil {
		return
	}
	state.presentation.query.Set(*s.input("production-service-query", ""))
	for _, v := range state.views {
		if v == nil {
			continue
		}
		if v.branchInput != nil {
			v.branchInput.Set(v.Branch)
		}
		if v.versionInput != nil {
			v.versionInput.Set(v.Version)
		}
	}
	state.presentation.changed.Update(func(n uint64) uint64 { return n + 1 })
	s.publishConfirmationDialog()
}

func (s *app) productionConfirmationVisible() bool {
	if s.confirmationDialogView == nil {
		s.confirmationDialogView = ui.NewSignal(s.confirmationDialog)
	}
	return s.confirmationDialogView.Get() != nil
}

func (s *app) productionAction(fn func()) func() {
	return func() {
		fn()
		s.publishProductionPresentation()
		s.refreshDesktop()
	}
}

// A progress event changes only the current step and its toast. Navigation,
// inputs, dialogs and other pages are reconciled at transaction boundaries.
func (s *app) publishProductionProgress(state *productionUIState) {
	if state.presentation != nil {
		state.presentation.changed.Update(func(n uint64) uint64 { return n + 1 })
	}
	if s.shell != nil {
		s.shell.productionProgress.Update(func(n uint64) uint64 { return n + 1 })
	}
}
