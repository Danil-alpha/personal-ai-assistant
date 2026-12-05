package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"personal-ai-assistant/internal/agent"
)

// interactiveApprover спрашивает пользователя в терминале перед изменением файлов.
// Ответ «a» разрешает все последующие изменения в этом запуске без вопросов.
type interactiveApprover struct {
	in       *bufio.Reader
	out      io.Writer
	allowAll bool
}

func newInteractiveApprover(in *bufio.Reader, out io.Writer) *interactiveApprover {
	return &interactiveApprover{in: in, out: out}
}

// Approve показывает, что именно агент собирается сделать, и ждёт ответа пользователя.
// Закрытый ввод (EOF) считается отказом, чтобы изменения не выполнялись без явного «да».
func (a *interactiveApprover) Approve(ctx context.Context, req agent.ApprovalRequest) (bool, error) {
	if a.allowAll {
		return true, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}

	fmt.Fprint(a.out, "\n--- Подтверждение изменения ---\n"+req.Summary())

	for {
		fmt.Fprint(a.out, "Разрешить? [y=да, a=да и больше не спрашивать, Enter/n=нет]: ")
		line, err := a.in.ReadString('\n')
		if err != nil && strings.TrimSpace(line) == "" {
			fmt.Fprintln(a.out)
			if errors.Is(err, io.EOF) {
				return false, nil
			}
			return false, err
		}

		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes", "д", "да":
			return true, nil
		case "a", "all", "всегда":
			a.allowAll = true
			return true, nil
		case "", "n", "no", "нет":
			return false, nil
		}
		fmt.Fprintln(a.out, "Введите y, a или n.")
	}
}
