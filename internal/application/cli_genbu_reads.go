package application

import (
	"context"
	"errors"
	"strings"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"
	"silverwing-go/internal/snowball/genbuapi"
)

func (a *App) resolveCLIGenbuService(ctx context.Context, selector string, allowGenbuFullName bool) (domain.AppConfig, domain.ServiceConfig, error) {
	cfg, err := a.Config.LoadForPreview(ctx)
	if err != nil {
		return cfg, domain.ServiceConfig{}, err
	}
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return cfg, domain.ServiceConfig{}, errors.New("请选择服务 ID 或唯一的服务名称")
	}
	service, err := cfg.Service(selector)
	if err != nil {
		matches := 0
		for _, candidate := range cfg.ServiceCatalog() {
			mapping := strings.TrimSpace(candidate.GenbuServiceName)
			if strings.EqualFold(candidate.DisplayName, selector) || strings.EqualFold(mapping, selector) ||
				allowGenbuFullName && strings.EqualFold(genbuapi.ResolveService(mapping).Name, selector) {
				service = candidate
				matches++
			}
		}
		switch {
		case matches == 0:
			return cfg, domain.ServiceConfig{}, err
		case matches > 1:
			return cfg, domain.ServiceConfig{}, errors.New("服务名称或 Genbu 映射不唯一，请指定服务 ID")
		}
	}
	if err := validateConfiguredGenbuService(service); err != nil {
		return cfg, domain.ServiceConfig{}, err
	}
	return cfg, service, nil
}

func validateConfiguredGenbuService(service domain.ServiceConfig) error {
	switch {
	case !service.Enabled:
		return errors.New("此服务已停用")
	case !service.GenbuProbeEnabled:
		return errors.New("此服务未开启 Genbu 探测")
	case strings.TrimSpace(service.GenbuServiceName) == "":
		return errors.New("此服务缺少 Genbu 服务映射")
	default:
		return nil
	}
}

type RemoteTagReader interface {
	ReadRemoteTag(context.Context, RemoteTagRequest) (RemoteTagResult, error)
}

type RemoteTagRequest struct {
	scope                          *genbuConfigPreviewScope
	Command, Service, Tag, Keyword string
	Page, TailLines                int
}

type RemoteTagResult struct {
	Service      string                      `json:"service"`
	GenbuService string                      `json:"genbuService"`
	Tag          string                      `json:"tag,omitempty"`
	Page         *production.GenbuTagPage    `json:"page,omitempty"`
	Status       *domain.GenbuTagProbeStatus `json:"status,omitempty"`
	Log          string                      `json:"log,omitempty"`
}

func (a *App) ReadRemoteTag(ctx context.Context, request RemoteTagRequest) (RemoteTagResult, error) {
	resolve := func(ctx context.Context) (domain.AppConfig, domain.ServiceConfig, error) {
		cfg, service, err := a.resolveServiceQuery(ctx, ServiceQuery{Selector: request.Service, scope: request.scope})
		if err == nil {
			err = validateConfiguredGenbuService(service)
		}
		return cfg, service, err
	}
	client, err := a.genbuClient(ctx)
	if err != nil {
		return RemoteTagResult{}, err
	}
	result, err := withServiceRead(ctx, resolve, func(cfg domain.AppConfig, service domain.ServiceConfig) (RemoteTagResult, error) {
		if err := client.CheckScope(ctx); err != nil {
			return RemoteTagResult{}, err
		}
		result := RemoteTagResult{Service: service.ID, GenbuService: strings.TrimSpace(service.GenbuServiceName), Tag: strings.TrimSpace(request.Tag)}
		var readErr error
		switch request.Command {
		case "remote-list":
			var page production.GenbuTagPage
			page, readErr = client.TagList(ctx, cfg, result.GenbuService, request.Keyword, request.Page)
			result.Page = &page
		case "query":
			var status domain.GenbuTagProbeStatus
			status, readErr = client.Status(ctx, cfg, result.GenbuService, result.Tag)
			result.Status = &status
		case "logs":
			result.Log, readErr = client.BuildLog(ctx, cfg, result.GenbuService, result.Tag, request.TailLines)
		default:
			return RemoteTagResult{}, errors.New("不支持的远端 Tag 查询")
		}
		if err := client.CheckScope(ctx); err != nil {
			return RemoteTagResult{}, err
		}
		return result, readErr
	})
	if err != nil {
		return RemoteTagResult{}, err
	}
	if result.Status != nil && result.Status.NotFound {
		return result, errors.New("Genbu 未找到该 Tag")
	}
	return result, ctx.Err()
}
