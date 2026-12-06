//go:build !windows

package tools

// decodeOutput на POSIX-системах вывод не меняет: локальная оболочка и docker пишут в UTF-8,
// а повреждённые байты, если они появятся, вычищает Agent Loop перед сохранением результата.
func decodeOutput(b []byte) string {
	return string(b)
}
