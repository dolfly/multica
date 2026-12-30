package handler

import (
	"fmt"

	skillpkg "github.com/multica-ai/multica/server/internal/skill"
)

// Manual writes use the existing skill import limits for stored UTF-8 text.
//
// A binary asset counts its real (decoded) byte length, not the length of the
// base64 text it travels as, so the cap means the same thing on every path.
func validateSkillWriteBudget(content string, files []CreateSkillFileRequest) error {
	contents := map[string][]byte{"SKILL.md": []byte(sanitizeNullBytes(content))}
	for _, file := range files {
		if !skillpkg.IsReservedContentPath(file.Path) {
			if file.IsBinary() {
				contents[file.Path] = file.Bytes()
				continue
			}
			contents[file.Path] = []byte(sanitizeNullBytes(file.Content))
		}
	}
	if len(contents)-1 > maxImportFileCount {
		return fmt.Errorf("skill exceeds the %d supporting file limit", maxImportFileCount)
	}
	total := 0
	for path, body := range contents {
		maxSize := maxImportFileSize
		if path == "SKILL.md" {
			maxSize = maxImportSkillMdSize
		}
		if len(body) > maxSize {
			return fmt.Errorf("skill file %q is %d bytes, exceeding the %d byte per-file limit", path, len(body), maxSize)
		}
		if path != "SKILL.md" {
			total += len(body)
		}
	}
	if total > maxImportTotalSize {
		return fmt.Errorf("skill supporting files total %d bytes, exceeding the %d byte total limit", total, maxImportTotalSize)
	}
	return nil
}

func validateSkillResponseBudget(skill SkillWithFilesResponse) error {
	files := make([]CreateSkillFileRequest, len(skill.Files))
	for i, file := range skill.Files {
		files[i] = CreateSkillFileRequest{
			Path:          file.Path,
			Content:       file.Content,
			ContentBase64: file.ContentBase64,
		}
	}
	return validateSkillWriteBudget(skill.Content, files)
}
