package telegram

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"git.cherryon.art/cherrygit/sngvy-intel/internal/config"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/queue"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/store"
)

type Bot struct {
	Token string
	Cfg   config.Config
	Queue *queue.Client
	Store *store.Store
	HTTP  *http.Client
}
type update struct {
	UpdateID int64          `json:"update_id"`
	Message  *message       `json:"message"`
	Callback *callbackQuery `json:"callback_query"`
}
type callbackQuery struct {
	ID   string `json:"id"`
	From struct {
		ID int64 `json:"id"`
	} `json:"from"`
	Message *message `json:"message"`
	Data    string   `json:"data"`
}
type actionToken struct {
	UserID int64  `json:"user_id"`
	ChatID int64  `json:"chat_id"`
	Action string `json:"action"`
}
type message struct {
	MessageID int64 `json:"message_id"`
	From      struct {
		ID int64 `json:"id"`
	} `json:"from"`
	Chat struct {
		ID int64 `json:"id"`
	} `json:"chat"`
	Text string `json:"text"`
}
type updatesResponse struct {
	OK     bool     `json:"ok"`
	Result []update `json:"result"`
}

func New(token string, c config.Config, q *queue.Client, s *store.Store) *Bot {
	return &Bot{Token: token, Cfg: c, Queue: q, Store: s, HTTP: &http.Client{Timeout: 40 * time.Second}}
}
func (b *Bot) Run(ctx context.Context) error {
	if len(b.Cfg.Telegram.AllowedUserIDs) == 0 || len(b.Cfg.Telegram.AllowedChatIDs) == 0 {
		return fmt.Errorf("telegram enabled but allowed_user_ids or allowed_chat_ids is empty; refusing to start")
	}
	var offset int64
	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		form := url.Values{"timeout": {"25"}, "offset": {strconv.FormatInt(offset, 10)}}
		req, e := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.telegram.org/bot"+b.Token+"/getUpdates", strings.NewReader(form.Encode()))
		if e != nil {
			return e
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, e := b.HTTP.Do(req)
		if e != nil {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(3 * time.Second):
				continue
			}
		}
		var data updatesResponse
		e = json.NewDecoder(resp.Body).Decode(&data)
		resp.Body.Close()
		if e != nil || !data.OK {
			time.Sleep(2 * time.Second)
			continue
		}
		for _, u := range data.Result {
			offset = u.UpdateID + 1
			if u.Message != nil {
				b.handle(ctx, u.Message)
			}
			if u.Callback != nil {
				b.handleCallback(ctx, u.Callback)
			}
		}
	}
}
func (b *Bot) allowed(m *message) bool {
	u, c := false, false
	for _, id := range b.Cfg.Telegram.AllowedUserIDs {
		if id == m.From.ID {
			u = true
		}
	}
	for _, id := range b.Cfg.Telegram.AllowedChatIDs {
		if id == m.Chat.ID {
			c = true
		}
	}
	return u && c
}
func (b *Bot) handle(ctx context.Context, m *message) {
	if !b.allowed(m) {
		_ = b.Store.Audit(ctx, fmt.Sprint(m.From.ID), "telegram.denied", fmt.Sprint(m.Chat.ID), "unauthorized command", "denied")
		return
	}
	parts := strings.Fields(m.Text)
	if len(parts) == 0 {
		return
	}
	var reply string
	switch parts[0] {
	case "/start", "/help":
		reply = "sngvy-intel\n/status — состояние\n/repos — список репозиториев\n/sync owner/repo — поставить синхронизацию в очередь"
	case "/status":
		reply = "API/worker управляются отдельно. Redis и SQLite проверяются readiness endpoint /readyz."
	case "/repos":
		rows, e := b.Store.DB.QueryContext(ctx, `SELECT owner,name,last_commit FROM repositories ORDER BY owner,name`)
		if e != nil {
			reply = "Ошибка чтения репозиториев"
		} else {
			defer rows.Close()
			var lines []string
			for rows.Next() {
				var o, n, s string
				_ = rows.Scan(&o, &n, &s)
				lines = append(lines, o+"/"+n+" — "+short(s))
			}
			reply = strings.Join(lines, "\n")
			if reply == "" {
				reply = "Репозитории ещё не синхронизировались"
			}
		}
	case "/sync":
		if len(parts) != 2 || !strings.Contains(parts[1], "/") {
			reply = "Использование: /sync owner/repo"
			break
		}
		pair := strings.SplitN(parts[1], "/", 2)
		var branch, profile string
		e := b.Store.DB.QueryRowContext(ctx, `SELECT branch,profile FROM repositories WHERE owner=? AND name=?`, pair[0], pair[1]).Scan(&branch, &profile)
		if e != nil {
			reply = "Репозиторий не найден в разрешённом manifest"
			break
		}
		payload, marshalErr := json.Marshal(queue.GitHubSyncPayload{Owner: pair[0], Repo: pair[1], Branch: branch, Profile: profile})
		id, idErr := store.NewJobID()
		if marshalErr != nil || idErr != nil {
			reply = "Не удалось подготовить задачу"
		} else {
			key := fmt.Sprintf("telegram:%d:github.sync:%s", m.From.ID, id)
			if err := b.Store.AcceptJob(ctx, id, queue.TaskGitHubSync, string(payload), key, fmt.Sprint(m.From.ID), parts[1]); err != nil {
				reply = "Не удалось сохранить задачу"
			} else {
				reply = "Задача принята: " + id
			}
		}
	default:
		reply = "Неизвестная команда. /help"
	}
	if parts[0] == "/start" || parts[0] == "/help" {
		b.sendMenu(ctx, m.Chat.ID, m.From.ID, reply)
	} else {
		b.send(ctx, m.Chat.ID, reply)
	}
}
func short(s string) string {
	if len(s) > 10 {
		return s[:10]
	}
	if s == "" {
		return "—"
	}
	return s
}
func (b *Bot) send(ctx context.Context, chat int64, text string) {
	body, _ := json.Marshal(map[string]any{"chat_id": chat, "text": text})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.telegram.org/bot"+b.Token+"/sendMessage", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, e := b.HTTP.Do(req)
	if e == nil {
		resp.Body.Close()
	}
}

func (b *Bot) issueToken(ctx context.Context, userID, chatID int64, action string) (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)
	payload, err := json.Marshal(actionToken{UserID: userID, ChatID: chatID, Action: action})
	if err != nil {
		return "", err
	}
	key := b.Queue.Namespace + ":telegram:action:" + token
	if err = b.Queue.Redis.Set(ctx, key, payload, 90*time.Second).Err(); err != nil {
		return "", err
	}
	return token, nil
}
func (b *Bot) sendMenu(ctx context.Context, chatID, userID int64, text string) {
	// Tokens are bound to the initiating user and chat, and are one-use.
	statusToken, e1 := b.issueToken(ctx, userID, chatID, "status")
	reposToken, e2 := b.issueToken(ctx, userID, chatID, "repos")
	if e1 != nil || e2 != nil {
		b.send(ctx, chatID, text)
		return
	}
	markup := map[string]any{"inline_keyboard": [][]map[string]string{{{"text": "Состояние", "callback_data": statusToken}, {"text": "Репозитории", "callback_data": reposToken}}}}
	body, _ := json.Marshal(map[string]any{"chat_id": chatID, "text": text, "reply_markup": markup})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.telegram.org/bot"+b.Token+"/sendMessage", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.HTTP.Do(req)
	if err == nil {
		resp.Body.Close()
	}
}
func (b *Bot) handleCallback(ctx context.Context, q *callbackQuery) {
	if q.Message == nil {
		return
	}
	if !containsID(b.Cfg.Telegram.AllowedUserIDs, q.From.ID) || !containsID(b.Cfg.Telegram.AllowedChatIDs, q.Message.Chat.ID) {
		_ = b.Store.Audit(ctx, fmt.Sprint(q.From.ID), "telegram.callback.denied", fmt.Sprint(q.Message.Chat.ID), "unauthorized callback", "denied")
		b.answerCallback(ctx, q.ID, "Доступ запрещён")
		return
	}
	key := b.Queue.Namespace + ":telegram:action:" + q.Data
	raw, err := b.Queue.Redis.GetDel(ctx, key).Bytes()
	if err != nil {
		b.answerCallback(ctx, q.ID, "Кнопка устарела или уже использована")
		return
	}
	var action actionToken
	if json.Unmarshal(raw, &action) != nil || action.UserID != q.From.ID || action.ChatID != q.Message.Chat.ID {
		b.answerCallback(ctx, q.ID, "Недействительное действие")
		return
	}
	var response string
	switch action.Action {
	case "status":
		response = "sngvy-intel: шлюз Telegram работает. Подробная готовность: /readyz на локальном API."
	case "repos":
		rows, e := b.Store.DB.QueryContext(ctx, `SELECT owner,name,last_commit FROM repositories ORDER BY owner,name`)
		if e != nil {
			response = "Ошибка чтения репозиториев"
		} else {
			defer rows.Close()
			lines := []string{}
			for rows.Next() {
				var o, n, sha string
				if rows.Scan(&o, &n, &sha) == nil {
					lines = append(lines, o+"/"+n+" — "+short(sha))
				}
			}
			response = strings.Join(lines, "\n")
			if response == "" {
				response = "Репозитории ещё не синхронизировались"
			}
		}
	default:
		response = "Неизвестное действие"
	}
	b.answerCallback(ctx, q.ID, "Готово")
	b.send(ctx, q.Message.Chat.ID, response)
}
func containsID(ids []int64, value int64) bool {
	for _, id := range ids {
		if id == value {
			return true
		}
	}
	return false
}
func (b *Bot) answerCallback(ctx context.Context, id, text string) {
	body, _ := json.Marshal(map[string]any{"callback_query_id": id, "text": text})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.telegram.org/bot"+b.Token+"/answerCallbackQuery", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.HTTP.Do(req)
	if err == nil {
		resp.Body.Close()
	}
}
