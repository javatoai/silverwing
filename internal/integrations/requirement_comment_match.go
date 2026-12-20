package integrations

import (
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/markdowntext"
)

const commentPublishTimeout = 45 * time.Second

// Matching never rewrites a draft or a remote comment. It tolerates Feishu's
// formatting of known uploaded images and preserves the surrounding source.
func matchPublishedComment(d *domain.RequirementCommentDraft, comments []domain.RequirementComment) (domain.RequirementComment, string) {
	return matchPublishedCommentWithEarlyTolerance(d, comments, 0)
}

func matchPublishedCommentWithEarlyTolerance(d *domain.RequirementCommentDraft, comments []domain.RequirementComment, earlyTolerance time.Duration) (domain.RequirementComment, string) {
	if d == nil || d.Attempt == nil {
		return domain.RequirementComment{}, "缺少本次发布记录，请保留草稿并核对原需求。"
	}
	images := d.ActiveImages()
	expected, err := comparableCommentBody(d.Attempt.Body, images)
	if err != nil {
		return domain.RequirementComment{}, "本次图片上传凭证不完整，暂不能确认发布结果。"
	}
	wanted := make(map[string]bool, len(images))
	for _, image := range images {
		if image.Upload == nil || image.Upload.Token == "" {
			return domain.RequirementComment{}, "本次图片上传凭证不完整，暂不能确认发布结果。"
		}
		wanted[image.Upload.Token] = true
	}
	seen := make(map[string]bool, len(expected.images))
	for _, token := range expected.images {
		seen[token] = true
	}
	if len(seen) != len(wanted) {
		return domain.RequirementComment{}, "发布快照中的图片与上传凭证不一致，请核对原需求。"
	}
	for token := range wanted {
		if !seen[token] {
			return domain.RequirementComment{}, "发布快照中的图片与上传凭证不一致，请核对原需求。"
		}
	}
	previous := make(map[string]bool, len(d.Attempt.BeforeIDs))
	for _, id := range d.Attempt.BeforeIDs {
		previous[id] = true
	}
	var matches []domain.RequirementComment
	sawNewCandidate := false
	reason := "尚未找到本次发布的新增评论，请稍后重新核对。"
	if d.Attempt.CommentID != "" {
		reason = "尚未读到本次返回编号对应的评论，请稍后重新核对。"
	}
	for _, c := range comments {
		if c.ID == "" || previous[c.ID] || c.ParentID != nil || d.Attempt.AuthorKey == "" || c.AuthorKey != d.Attempt.AuthorKey {
			continue
		}
		sawNewCandidate = true
		if d.Attempt.CommentID != "" {
			if c.ID != d.Attempt.CommentID {
				continue
			}
		} else if !commentCreatedInPublishWindow(d.Attempt.StartedAt, c.CreatedAt, earlyTolerance) {
			reason = "新增评论的创建时间无法确认属于本次发布，请核对原需求。"
			continue
		}
		body, bodyErr := comparableCommentBody(c.Content, images)
		if bodyErr != nil || !expected.matches(body) {
			reason = "新增评论的正文或图片凭证与本次发布不一致，请核对原需求。"
			continue
		}
		if d.Attachment != nil {
			if d.Attachment.Upload == nil || c.AttachmentURL == nil || !commentUploadURLMatches(*c.AttachmentURL, *d.Attachment.Upload) {
				reason = "新增评论的附件凭证与本次上传不一致，请核对原需求。"
				continue
			}
		} else if c.AttachmentURL != nil {
			reason = "新增评论包含本次未上传的附件，请核对原需求。"
			continue
		}
		matches = append(matches, c)
	}
	if len(matches) == 1 {
		return matches[0], ""
	}
	if len(matches) > 1 {
		reason = "找到多条符合本次内容的新增评论，无法唯一确认，请核对原需求。"
	}
	if len(matches) == 0 && !sawNewCandidate && d.Attempt.CommentID == "" {
		for _, c := range comments {
			if !previous[c.ID] || c.ParentID != nil || d.Attempt.AuthorKey == "" || c.AuthorKey != d.Attempt.AuthorKey {
				continue
			}
			body, bodyErr := comparableCommentBody(c.Content, images)
			if bodyErr != nil || !expected.matches(body) {
				continue
			}
			if d.Attachment != nil {
				if d.Attachment.Upload == nil || c.AttachmentURL == nil || !commentUploadURLMatches(*c.AttachmentURL, *d.Attachment.Upload) {
					continue
				}
			} else if c.AttachmentURL != nil {
				continue
			}
			reason = "相同内容的评论在本次发布前已存在；尚未找到本次新增评论，请先核对原需求。"
			break
		}
	}
	return domain.RequirementComment{}, reason
}

func commentCreatedInPublishWindow(started, created string, earlyTolerance time.Duration) bool {
	start, err := time.Parse(time.RFC3339Nano, started)
	if err != nil {
		return false
	}
	stamp, err := time.Parse(time.RFC3339Nano, created)
	if err != nil {
		// Feishu's unzoned comment timestamps are China Standard Time, not
		// the machine's local timezone. FixedZone also works on Windows
		// installations without an IANA timezone database.
		stamp, err = time.ParseInLocation("2006-01-02 15:04:05", created, time.FixedZone("Asia/Shanghai", 8*60*60))
	}
	if err != nil {
		return false
	}
	stamp = stamp.Truncate(time.Second)
	return !stamp.Before(start.Truncate(time.Second).Add(-earlyTolerance)) && !stamp.After(start.Add(commentPublishTimeout).Truncate(time.Second))
}

func commentUploadURLMatches(raw string, receipt domain.CommentUpload) bool {
	if receipt.Token == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	if receipt.URL != "" && raw == receipt.URL {
		return true
	}
	const prefix = "/goapi/v5/platform/file/stream/download/"
	if u.Host != "project.feishu.cn" || !strings.HasPrefix(u.EscapedPath(), prefix) {
		return false
	}
	tail := strings.TrimPrefix(u.EscapedPath(), prefix)
	if tail == "" || strings.Contains(tail, "/") {
		return false
	}
	token, err := url.PathUnescape(tail)
	return err == nil && token == receipt.Token
}

type commentImageReplacement struct {
	start, end      int
	paragraphTextAt int
	token, title    string
}

type commentBodyComparison struct {
	exact, paragraphSpacing string
	images                  []string
}

func (b commentBodyComparison) matches(other commentBodyComparison) bool {
	return slices.Equal(b.images, other.images) &&
		(b.exact == other.exact || b.paragraphSpacing != "" && b.paragraphSpacing == other.paragraphSpacing)
}

func comparableCommentBody(source string, images []domain.CommentDraftAsset) (commentBodyComparison, error) {
	if len(images) == 0 {
		return commentBodyComparison{exact: normalizedCommentSource(source)}, nil
	}
	var replacements []commentImageReplacement
	var visit func(markdowntext.Node) error
	visit = func(node markdowntext.Node) error {
		if node.Kind == "image" {
			for _, asset := range images {
				if asset.Upload == nil || !commentUploadURLMatches(node.Destination, *asset.Upload) {
					continue
				}
				if node.Range.Start < 0 || node.Range.End <= node.Range.Start || node.Range.End > len(source) {
					return fmt.Errorf("invalid uploaded image range or title")
				}
				end := adjacentCommentUploadAnnotationEnd(source, node.Range.End, asset.Upload.Token)
				replacements = append(replacements, commentImageReplacement{start: node.Range.Start, end: end, token: asset.Upload.Token, title: node.Title})
				return nil
			}
		}
		for _, child := range node.Children {
			if err := visit(child); err != nil {
				return err
			}
		}
		return nil
	}
	_, blocks := markdowntext.ParseDocument(source)
	for i, block := range blocks {
		before := len(replacements)
		if err := visit(block); err != nil {
			return commentBodyComparison{}, err
		}
		if before == len(replacements) || block.Kind != "paragraph" || len(block.Children) == 0 || block.Children[0].Kind != "image" {
			continue
		}
		image := &replacements[before]
		if image.start == block.Range.Start && image.start == block.Children[0].Range.Start {
			image.paragraphTextAt = commentImageParagraphTextStart(source, blocks, i, *image)
		}
	}
	sort.Slice(replacements, func(i, j int) bool { return replacements[i].start < replacements[j].start })
	var exact, paragraphSpacing strings.Builder
	var comparison commentBodyComparison
	position, paragraphPosition := 0, 0
	for _, image := range replacements {
		if image.start < position || image.start < paragraphPosition {
			return commentBodyComparison{}, fmt.Errorf("overlapping image ranges")
		}
		mark := "\x00sw-comment-image:" + image.token + "\x00"
		if image.title != "" {
			mark += "title:" + image.title + "\x00"
		}
		exact.WriteString(source[position:image.start])
		exact.WriteString(mark)
		paragraphSpacing.WriteString(source[paragraphPosition:image.start])
		paragraphSpacing.WriteString(mark)
		comparison.images = append(comparison.images, image.token)
		position, paragraphPosition = image.end, image.end
		if image.paragraphTextAt > 0 {
			paragraphSpacing.WriteString("\x00image-paragraph-break\x00")
			paragraphPosition = image.paragraphTextAt
		}
	}
	exact.WriteString(source[position:])
	paragraphSpacing.WriteString(source[paragraphPosition:])
	comparison.exact = normalizedCommentSource(exact.String())
	comparison.paragraphSpacing = normalizedCommentSource(paragraphSpacing.String())
	return comparison, nil
}

func normalizedCommentSource(source string) string {
	return strings.TrimSpace(strings.ReplaceAll(source, "\r\n", "\n"))
}

// Feishu may turn the text directly below a standalone uploaded image into its
// own paragraph. Mark that boundary only when the image starts a top-level
// paragraph. A table, heading, or other block cannot match through this marker.
func commentImageParagraphTextStart(source string, blocks []markdowntext.Node, index int, image commentImageReplacement) int {
	if image.start > 0 && source[image.start-1] != '\n' {
		return 0
	}
	first := commentLineBreakLength(source[image.end:])
	if first == 0 {
		return 0
	}
	textAt := image.end + first
	second := commentLineBreakLength(source[textAt:])
	if second > 0 {
		textAt += second
		if index+1 == len(blocks) || blocks[index+1].Kind != "paragraph" || blocks[index+1].Range.Start != textAt {
			return 0
		}
	} else if textAt >= blocks[index].Range.End {
		return 0
	}
	if textAt >= len(source) || strings.ContainsRune(" \t\r\n", rune(source[textAt])) {
		return 0
	}
	return textAt
}

func commentLineBreakLength(source string) int {
	if strings.HasPrefix(source, "\r\n") {
		return 2
	}
	if strings.HasPrefix(source, "\n") {
		return 1
	}
	return 0
}

func adjacentCommentUploadAnnotationEnd(source string, end int, token string) int {
	start, newlines := end, 0
	for start < len(source) && strings.ContainsRune(" \t\r\n", rune(source[start])) {
		if source[start] == '\n' {
			newlines++
		}
		if newlines > 1 {
			return end
		}
		start++
	}
	if !strings.HasPrefix(source[start:], "<!--") {
		return end
	}
	stop := strings.Index(source[start+4:], "-->")
	if stop < 0 || strings.TrimSpace(source[start+4:start+4+stop]) != token {
		return end
	}
	return start + 4 + stop + 3
}
