package desktop

import (
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

type requirementListFilter string

const (
	requirementListAll      requirementListFilter = "全部需求"
	requirementListActive   requirementListFilter = "未结束"
	requirementListComplete requirementListFilter = "已结束"
	requirementListUnlinked requirementListFilter = "未建任务"
	requirementListLinked   requirementListFilter = "已建任务"
	requirementListArchived requirementListFilter = "仅关联归档任务"
)

func requirementLinkedKey(link string) string {
	if parsed := domain.ParseFeishuWorkItemLink(link); parsed != nil {
		return strings.Join([]string{parsed.Space, parsed.Kind, parsed.WorkItemID}, "\x00")
	}
	return strings.TrimSpace(link)
}

func linkedRequirements(tasks []task) map[string][]requirementLinkedTask {
	index := make(map[string][]requirementLinkedTask)
	for _, item := range tasks {
		if key := requirementLinkedKey(item.requirementURL); item.id != "" && key != "" {
			index[key] = append(index[key], requirementLinkedTask{
				key: taskNavigationKey(item), name: firstNonEmpty(item.title, item.id), archived: item.archived,
			})
		}
	}
	return index
}

func filterRequirementList(items []application.Requirement, query string, filter requirementListFilter, linked map[string][]requirementLinkedTask) []application.Requirement {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 && filter == requirementListAll {
		return items
	}
	result := make([]application.Requirement, 0, len(items))
	for _, item := range items {
		if requirementMatchesListFilter(item, filter, linked) && requirementMatchesSearch(item, terms) {
			result = append(result, item)
		}
	}
	return result
}

func requirementMatchesListFilter(item application.Requirement, filter requirementListFilter, linked map[string][]requirementLinkedTask) bool {
	switch filter {
	case requirementListActive, requirementListComplete:
		return (taskIndexStatusGroup(item.Status) == taskIndexGroupComplete) == (filter == requirementListComplete)
	case requirementListUnlinked, requirementListLinked:
		return (len(linked[requirementLinkedKey(item.URL)]) != 0) == (filter == requirementListLinked)
	case requirementListArchived:
		tasks := linked[requirementLinkedKey(item.URL)]
		if len(tasks) == 0 {
			return false
		}
		for _, item := range tasks {
			if !item.archived {
				return false
			}
		}
	}
	return true
}

func requirementMatchesSearch(item application.Requirement, terms []string) bool {
	if len(terms) == 0 {
		return true
	}
	id := ""
	if link := domain.ParseFeishuWorkItemLink(item.URL); link != nil {
		id = link.WorkItemID
	}
	text := strings.ToLower(strings.Join([]string{item.Title, item.ID, item.WorkItem.ID, id}, " "))
	for _, term := range terms {
		if !strings.Contains(text, term) {
			return false
		}
	}
	return true
}
