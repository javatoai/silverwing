package desktop

import (
	"fmt"

	"silverwing-go/internal/application"
)

type productionReadScope struct {
	home, profile, config string
}

func (s *app) productionReadScope() productionReadScope {
	return productionReadScope{s.snapshot.Home, s.snapshot.ProfileID, s.currentProductionScope()}
}

func (scope productionReadScope) current(s *app, state *productionUIState) bool {
	return s.releaseUnit.state.production == state && s.page == "production" &&
		s.productionAvailable() && state.loadedHome == scope.home && s.snapshot.Home == scope.home &&
		s.snapshot.ProfileID == scope.profile && s.currentProductionScope() == scope.config
}

func readResultData[T any](result application.ActionResult, err error) (T, error) {
	var zero T
	if err != nil {
		return zero, err
	}
	v, ok := result.Data.(T)
	if !ok {
		return zero, fmt.Errorf("无法识别查询结果")
	}
	return v, nil
}
