package web

import (
	"html"
	"regexp"
	"strings"
)

// dropBlocks - содержимое этих элементов не является видимым текстом.
var dropBlocks = regexp.MustCompile(`(?is)<(script|style|noscript|svg|head|template|iframe)\b[^>]*>.*?</(script|style|noscript|svg|head|template|iframe)>`)

var htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)

// blockTags - блочные элементы заменяются на перевод строки, чтобы абзацы не склеивались.
var blockTags = regexp.MustCompile(`(?i)</?(p|div|br|li|ul|ol|h[1-6]|tr|td|th|table|section|article|header|footer|nav|blockquote|pre|hr|article|aside|main|dl|dt|dd|address|figure|figcaption)\b[^>]*>`)

var anyTag = regexp.MustCompile(`(?s)<[^>]*>`)

var horizontalSpaces = regexp.MustCompile(`[ \t\r\f\v]+`)

var blankLines = regexp.MustCompile(`\n\s*\n+`)

// stripHTML превращает HTML-документ в читаемый текст: убирает служебные блоки,
// комментарии и теги, раскодирует сущности и схлопывает лишние пробелы.
func stripHTML(content string) string {
	text := dropBlocks.ReplaceAllString(content, " ")
	text = htmlComment.ReplaceAllString(text, " ")
	text = blockTags.ReplaceAllString(text, "\n")
	text = anyTag.ReplaceAllString(text, "")
	text = html.UnescapeString(text)
	text = strings.ReplaceAll(text, "\u00a0", " ")

	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(horizontalSpaces.ReplaceAllString(line, " "))
	}
	text = blankLines.ReplaceAllString(strings.Join(lines, "\n"), "\n\n")
	return strings.TrimSpace(text)
}
