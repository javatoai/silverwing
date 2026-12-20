package production

import (
	"context"
	"errors"
	"strings"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/snowball/genbuapi"
)

type GenbuServiceTraffic = genbuapi.ServiceTrafficSnapshot

func (g NativeGenbu) Traffic(ctx context.Context, cfg domain.AppConfig, env, service string) (GenbuServiceTraffic, error) {
	env, err := serviceEnvironment(env)
	if err != nil {
		return GenbuServiceTraffic{}, err
	}
	service = strings.TrimSpace(service)
	if !genbuName(service) {
		return GenbuServiceTraffic{}, errors.New("请先配置有效的 Genbu 服务名")
	}
	ctx, client, err := g.client(ctx, cfg)
	if err != nil {
		return GenbuServiceTraffic{}, err
	}
	result, err := client.QueryServiceTraffic(ctx, genbuapi.ServiceTrafficRequest{Service: service, Environment: env})
	if scopeErr := checkGenbuReadScope(ctx); scopeErr != nil {
		return GenbuServiceTraffic{}, scopeErr
	}
	if err != nil {
		var groupErr *genbuapi.ServiceTrafficGroupError
		if errors.As(err, &groupErr) {
			return GenbuServiceTraffic{}, &genbuapi.ServiceTrafficGroupError{
				Environment: groupErr.Environment,
				GroupName:   groupErr.GroupName,
				Err:         genbuReadError(ctx, cfg, client, groupErr.Err),
			}
		}
		return GenbuServiceTraffic{}, genbuReadError(ctx, cfg, client, err)
	}
	result.Environment = genbuResponseEnvironment(result.Environment)
	if result.Environment != env || result.Service != genbuapi.ResolveService(service).Name {
		return GenbuServiceTraffic{}, errors.New("Genbu 返回的流量配置服务或环境不匹配")
	}
	return result, nil
}
