package desktop

import (
	"cmp"
	"slices"
	"strings"

	"silverwing-go/internal/delivery"
	"silverwing-go/internal/domain"
)

const tagReleaseNoticeCopiedPrefix = "已复制：\n\n"
const tagReleaseNoticeRecipientSeparator = "\n\n请发送给："

func (s *app) tagReleaseNoticeCopy(taskID string, group tagHistoryGroup) (text, feedback string) {
	// Re-read the complete group locally because a retained click handler may
	// run after a probe refresh or a change to a filtered-out record.
	operations := make([]domain.TagOperation, 0, len(group.Item.Operations))
	for _, record := range s.taskTagHistoryRecords(taskID) {
		if group.Item.BatchID == nil {
			if record.ID != group.Item.GroupID || strings.TrimSpace(record.BatchID) != "" {
				continue
			}
		} else if record.BatchID != *group.Item.BatchID {
			continue
		}
		operation := tagHistoryOperation(record)
		operation.GenbuStatus = s.tagHistoryGenbuStatus(taskID, record.ID, record.GenbuStatus)
		operations = append(operations, operation)
	}
	slices.SortStableFunc(operations, func(a, b domain.TagOperation) int {
		if order := cmp.Compare(a.CreatedAt, b.CreatedAt); order != 0 {
			return order
		}
		return cmp.Compare(a.OperationID, b.OperationID)
	})

	item := s.taskUnit.taskByID(taskID)
	metadata := s.taskRequirementMetadataFor(item).Metadata
	var cachedTitle string
	if metadata.Title != nil {
		cachedTitle = *metadata.Title
	}
	title := firstNonEmpty(cachedTitle, item.requirementTitle, item.title, group.Item.FolderName, "未命名需求")
	config, err := s.readSnapshotAppConfig()
	probeAvailable := err == nil && s.integrationReady("genbu")
	text = delivery.FormatTagAnnouncement(title, operations, func(serviceID string) string {
		if !probeAvailable {
			return ""
		}
		return tagHistoryGenbuProbeService(config, serviceID)
	})

	var names []string
	seen := make(map[string]bool)
	for _, name := range requirementPeopleNames(metadata.Participants.QCOwners) {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	recipients := firstNonEmpty(strings.Join(names, "、"), "未设置测试负责人")
	return text, tagReleaseNoticeCopiedPrefix + text + tagReleaseNoticeRecipientSeparator + recipients
}

func isTagReleaseNoticeCopiedMessage(message string) bool {
	if !strings.HasPrefix(message, tagReleaseNoticeCopiedPrefix) {
		return false
	}
	separator := strings.LastIndex(message, tagReleaseNoticeRecipientSeparator)
	if separator <= len(tagReleaseNoticeCopiedPrefix) {
		return false
	}
	recipients := message[separator+len(tagReleaseNoticeRecipientSeparator):]
	return recipients != "" && strings.TrimSpace(recipients) == recipients
}
