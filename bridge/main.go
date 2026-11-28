// WhatsApp Police for Windows - WhatsApp sidecar.
//
// Speaks one JSON object per line: commands in on stdin, events out on stdout.
// Built on whatsmeow. The Qt app starts this process and talks to it.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
	_ "modernc.org/sqlite"
)

const maxMsgsPerChat = 500

type chatEntry struct {
	JID      string `json:"jid"`
	Name     string `json:"name"`
	IsGroup  bool   `json:"isGroup"`
	LastText string `json:"lastText"`
	LastTs   int64  `json:"lastTs"`
	Unread   int    `json:"unread"`
}

type msgEntry struct {
	ID           string `json:"id"`
	Chat         string `json:"chat"`
	Sender       string `json:"sender"`
	SenderName   string `json:"senderName"`
	Text         string `json:"text"`
	QuotedText   string `json:"quotedText"`
	QuotedSender string `json:"quotedSender"`
	Ts           int64  `json:"ts"`
	FromMe       bool   `json:"fromMe"`
}

type command struct {
	Cmd         string `json:"cmd"`
	Phone       string `json:"phone"`
	Chat        string `json:"chat"`
	Text        string `json:"text"`
	Limit       int    `json:"limit"`
	QuoteID     string `json:"quoteId"`
	QuoteSender string `json:"quoteSender"`
	QuoteText   string `json:"quoteText"`
}

type bridge struct {
	mu      sync.Mutex
	outMu   sync.Mutex
	client  *whatsmeow.Client
	dbDir   string

	chats  map[string]*chatEntry
	msgs   map[string][]*msgEntry
	seen   map[string]bool
	meJID  string
	linked bool

	pairingOK bool
	saveTimer *time.Timer
}

func main() {
	dbDir := ""
	if len(os.Args) > 1 {
		dbDir = os.Args[1]
	}
	if dbDir == "" {
		exe, err := os.Executable()
		if err == nil {
			dbDir = filepath.Join(filepath.Dir(exe), "data")
		} else {
			dbDir = "data"
		}
	}
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "data dir:", err)
		os.Exit(1)
	}
	b := &bridge{
		dbDir: dbDir,
		chats: make(map[string]*chatEntry),
		msgs:  make(map[string][]*msgEntry),
		seen:  make(map[string]bool),
	}
	b.load()
	b.start()

	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var c command
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			b.emit(map[string]any{"ev": "error", "text": "bad command: " + err.Error()})
			continue
		}
		switch c.Cmd {
		case "pair":
			go b.pair(c.Phone)
		case "chats":
			b.emitChats()
		case "messages":
			b.emitMessages(c.Chat, c.Limit)
		case "send":
			go b.send(c.Chat, c.Text, c.QuoteID, c.QuoteSender, c.QuoteText)
		case "me":
			b.emit(map[string]any{"ev": "me", "jid": b.me(), "name": b.meName(), "phone": b.mePhone()})
		case "logout":
			go b.logout()
		case "quit":
			b.stop()
			return
		}
	}
	// stdin closed: the UI is gone.
	b.stop()
}

// ---------------- lifecycle ----------------

func (b *bridge) start() {
	b.emit(map[string]any{"ev": "state", "state": "connecting"})
	ctx := context.Background()
	dbPath := filepath.Join(b.dbDir, "wa.db")
	container, err := sqlstore.New(ctx, "sqlite", "file:"+dbPath+"?_pragma=foreign_keys(1)", waLog.Noop)
	if err != nil {
		b.emit(map[string]any{"ev": "error", "text": "store: " + err.Error()})
		return
	}
	deviceStore, err := container.GetFirstDevice(ctx)
	if err != nil {
		b.emit(map[string]any{"ev": "error", "text": "device store: " + err.Error()})
		return
	}
	client := whatsmeow.NewClient(deviceStore, waLog.Noop)
	client.AddEventHandler(b.onEvent)

	b.mu.Lock()
	b.client = client
	b.linked = client.Store.ID != nil
	if client.Store.ID != nil {
		b.meJID = client.Store.ID.String()
	}
	b.mu.Unlock()

	if err := client.Connect(); err != nil {
		b.emit(map[string]any{"ev": "error", "text": "connect: " + err.Error()})
		return
	}
	if b.isLinked() {
		b.emit(map[string]any{"ev": "state", "state": "connected"})
		b.emitMe()
		b.emitChats()
	}
}

func (b *bridge) stop() {
	b.mu.Lock()
	c := b.client
	b.mu.Unlock()
	if c != nil {
		c.Disconnect()
	}
}

func (b *bridge) isLinked() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.linked
}

// pair asks WhatsApp for an 8-character pairing code for the phone number.
func (b *bridge) pair(phone string) {
	phone = strings.TrimSpace(phone)
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, phone)
	if len(digits) < 8 {
		b.emit(map[string]any{"ev": "pair_error", "error": "Enter the full number with country code, e.g. +201234567890"})
		return
	}
	phone = "+" + digits
	b.mu.Lock()
	c := b.client
	ready := b.pairingOK
	b.mu.Unlock()
	if c == nil {
		b.emit(map[string]any{"ev": "pair_error", "error": "Still connecting to WhatsApp, try again in a few seconds"})
		return
	}
	if c.Store.ID != nil {
		b.emit(map[string]any{"ev": "pair_error", "error": "This device is already linked"})
		return
	}
	if !ready {
		b.emit(map[string]any{"ev": "pair_error", "error": "Still connecting to WhatsApp, try again in a few seconds"})
		return
	}
	b.emit(map[string]any{"ev": "pair_status", "text": "Requesting a code for " + phone + " ..."})
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	code, err := c.PairPhone(ctx, phone, true, whatsmeow.PairClientChrome, "Chrome (Linux)")
	if err != nil {
		b.emit(map[string]any{"ev": "pair_error", "error": err.Error()})
		return
	}
	b.emit(map[string]any{"ev": "pairing", "code": code, "phone": phone})
}

func (b *bridge) logout() {
	b.mu.Lock()
	c := b.client
	b.mu.Unlock()
	if c == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.Logout(ctx); err != nil {
		b.emit(map[string]any{"ev": "error", "text": "logout: " + err.Error()})
	}
}

// ---------------- commands ----------------

func (b *bridge) send(chatJID, text, quoteID, quoteSender, quoteText string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	b.mu.Lock()
	c := b.client
	b.mu.Unlock()
	if c == nil {
		b.emit(map[string]any{"ev": "error", "text": "not connected"})
		return
	}
	jid, err := types.ParseJID(chatJID)
	if err != nil {
		b.emit(map[string]any{"ev": "error", "text": "bad chat: " + err.Error()})
		return
	}
	var msg *waE2E.Message
	if quoteID == "" {
		msg = &waE2E.Message{Conversation: proto.String(text)}
	} else {
		ci := &waE2E.ContextInfo{StanzaID: proto.String(quoteID)}
		if quoteSender != "" {
			ci.Participant = proto.String(quoteSender)
		}
		if quoteText != "" {
			ci.QuotedMessage = &waE2E.Message{Conversation: proto.String(quoteText)}
		}
		msg = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text), ContextInfo: ci}}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := c.SendMessage(ctx, jid, msg)
	if err != nil {
		b.emit(map[string]any{"ev": "send_failed", "chat": chatJID, "text": text, "error": err.Error()})
		return
	}
	m := &msgEntry{ID: resp.ID, Chat: chatJID, Sender: b.me(), Text: text, Ts: time.Now().Unix(), FromMe: true}
	if quoteID != "" {
		m.QuotedText = quoteText
		m.QuotedSender = quoteSender
	}
	if b.addMsg(m) {
		b.emit(map[string]any{"ev": "message", "chat": chatJID, "msg": m})
	}
	b.emitChats()
	b.scheduleSave()
}

func (b *bridge) emitChats() {
	b.mu.Lock()
	list := make([]*chatEntry, 0, len(b.chats))
	for _, c := range b.chats {
		cp := *c
		list = append(list, &cp)
	}
	b.mu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].LastTs > list[j].LastTs })
	b.emit(map[string]any{"ev": "chats", "chats": list})
}

func (b *bridge) emitMessages(chatJID string, limit int) {
	b.mu.Lock()
	if c, ok := b.chats[chatJID]; ok && c.Unread != 0 {
		c.Unread = 0
		b.scheduleSaveLocked()
	}
	msgs := b.msgs[chatJID]
	if limit > 0 && len(msgs) > limit {
		msgs = msgs[len(msgs)-limit:]
	}
	cp := make([]*msgEntry, len(msgs))
	copy(cp, msgs)
	b.mu.Unlock()
	if cp == nil {
		cp = []*msgEntry{}
	}
	b.emit(map[string]any{"ev": "messages", "chat": chatJID, "messages": cp})
}

func (b *bridge) emitMe() {
	b.emit(map[string]any{"ev": "me", "jid": b.me(), "name": b.meName(), "phone": b.mePhone()})
}

// ---------------- events from whatsmeow ----------------

func (b *bridge) onEvent(evt interface{}) {
	switch v := evt.(type) {
	case *events.QR:
		b.mu.Lock()
		b.pairingOK = true
		b.mu.Unlock()
		b.emit(map[string]any{"ev": "state", "state": "awaiting_phone"})
	case *events.PairSuccess:
		b.mu.Lock()
		b.linked = true
		b.meJID = v.ID.String()
		b.mu.Unlock()
		b.emit(map[string]any{"ev": "state", "state": "connected"})
		b.emitMe()
		b.emitChats()
	case *events.PairError:
		b.emit(map[string]any{"ev": "pair_error", "error": v.Error.Error()})
	case *events.Connected:
		b.mu.Lock()
		b.linked = true
		if b.client != nil && b.client.Store.ID != nil {
			b.meJID = b.client.Store.ID.String()
		}
		b.mu.Unlock()
		b.emit(map[string]any{"ev": "state", "state": "connected"})
		b.emitMe()
	case *events.Disconnected:
		b.emit(map[string]any{"ev": "state", "state": "disconnected"})
	case *events.LoggedOut:
		b.mu.Lock()
		b.linked = false
		b.meJID = ""
		b.mu.Unlock()
		b.emit(map[string]any{"ev": "state", "state": "logged_out"})
	case *events.Message:
		b.handleMessage(&v.Info, v.Message)
	case *events.HistorySync:
		go b.handleHistorySync(v.Data)
	case *events.OfflineSyncCompleted:
		b.emitChats()
	}
}

// ---------------- messages ----------------

func skipChat(jid string) bool {
	return strings.Contains(jid, "@broadcast") || strings.Contains(jid, "@newsletter") || jid == ""
}

func caption(prefix, cap string) string {
	if cap != "" {
		return prefix + " " + cap
	}
	return prefix
}

// quoteOf pulls the quoted-message info out of an incoming message.
func quoteOf(m *waE2E.Message) (id, sender, text string) {
	if m == nil {
		return
	}
	var ci *waE2E.ContextInfo
	switch {
	case m.GetExtendedTextMessage() != nil:
		ci = m.GetExtendedTextMessage().GetContextInfo()
	case m.GetImageMessage() != nil:
		ci = m.GetImageMessage().GetContextInfo()
	case m.GetVideoMessage() != nil:
		ci = m.GetVideoMessage().GetContextInfo()
	case m.GetAudioMessage() != nil:
		ci = m.GetAudioMessage().GetContextInfo()
	case m.GetDocumentMessage() != nil:
		ci = m.GetDocumentMessage().GetContextInfo()
	case m.GetStickerMessage() != nil:
		ci = m.GetStickerMessage().GetContextInfo()
	}
	if ci == nil {
		return "", "", ""
	}
	id = ci.GetStanzaID()
	sender = ci.GetParticipant()
	if qm := ci.GetQuotedMessage(); qm != nil {
		text, _ = extractText(qm)
	}
	return id, sender, text
}

func extractText(m *waE2E.Message) (string, bool) {
	if m == nil {
		return "", false
	}
	if t := m.GetConversation(); t != "" {
		return t, true
	}
	if et := m.GetExtendedTextMessage(); et != nil && et.GetText() != "" {
		return et.GetText(), true
	}
	if im := m.GetImageMessage(); im != nil {
		return caption("[photo]", im.GetCaption()), true
	}
	if vm := m.GetVideoMessage(); vm != nil {
		return caption("[video]", vm.GetCaption()), true
	}
	if am := m.GetAudioMessage(); am != nil {
		if am.GetPTT() {
			return "[voice]", true
		}
		return "[audio]", true
	}
	if dm := m.GetDocumentMessage(); dm != nil {
		return caption("[file]", dm.GetCaption()), true
	}
	if m.GetStickerMessage() != nil {
		return "[sticker]", true
	}
	if m.GetLocationMessage() != nil || m.GetLiveLocationMessage() != nil {
		return "[location]", true
	}
	if m.GetContactMessage() != nil || m.GetContactsArrayMessage() != nil {
		return "[contact]", true
	}
	if pm := m.GetPollCreationMessage(); pm != nil {
		return caption("[poll]", pm.GetName()), true
	}
	return "", false
}

func (b *bridge) handleMessage(info *types.MessageInfo, msg *waE2E.Message) {
	text, ok := extractText(msg)
	if !ok {
		return
	}
	chatJID := info.Chat.String()
	if skipChat(chatJID) {
		return
	}
	_, qSender, qText := quoteOf(msg)
	m := &msgEntry{
		ID:           info.ID,
		Chat:         chatJID,
		Sender:       info.Sender.String(),
		SenderName:   info.PushName,
		Text:         text,
		QuotedText:   qText,
		QuotedSender: qSender,
		Ts:           info.Timestamp.Unix(),
		FromMe:       info.IsFromMe,
	}
	if m.ID == "" {
		return
	}
	if !b.addMsg(m) {
		return
	}
	if !info.IsGroup && info.PushName != "" {
		b.setChatProps(chatJID, info.PushName, false)
	}
	b.emit(map[string]any{"ev": "message", "chat": chatJID, "msg": m})
	b.emitChats()
	b.scheduleSave()
}

func (b *bridge) handleHistorySync(data *waHistorySync.HistorySync) {
	if data == nil {
		return
	}
	added := 0
	for _, conv := range data.GetConversations() {
		jid := conv.GetID()
		if skipChat(jid) {
			continue
		}
		isGroup := strings.HasSuffix(jid, "@g.us")
		name := conv.GetDisplayName()
		if name == "" {
			name = conv.GetName()
		}
		b.ensureChat(jid, isGroup)
		if name != "" {
			b.setChatProps(jid, name, isGroup)
		}
		for _, hm := range conv.GetMessages() {
			wmi := hm.GetMessage()
			if wmi == nil {
				continue
			}
			key := wmi.GetKey()
			text, ok := extractText(wmi.GetMessage())
			if key == nil || !ok {
				continue
			}
			id := key.GetID()
			if id == "" {
				continue
			}
			fromMe := key.GetFromMe()
			sender := key.GetParticipant()
			if sender == "" {
				if fromMe {
					sender = b.me()
				} else {
					sender = jid
				}
			}
			_, qSender, qText := quoteOf(wmi.GetMessage())
			if b.addMsg(&msgEntry{
				ID:           id,
				Chat:         jid,
				Sender:       sender,
				SenderName:   wmi.GetPushName(),
				Text:         text,
				QuotedText:   qText,
				QuotedSender: qSender,
				Ts:           int64(wmi.GetMessageTimestamp()),
				FromMe:       fromMe,
			}) {
				added++
			}
		}
	}
	if added > 0 {
		b.sortAll()
		b.emitChats()
		b.scheduleSave()
	}
}

// ---------------- store ----------------

func (b *bridge) me() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.meJID
}

func (b *bridge) meName() string {
	b.mu.Lock()
	c := b.client
	b.mu.Unlock()
	if c == nil {
		return ""
	}
	return c.Store.PushName
}

func (b *bridge) mePhone() string {
	b.mu.Lock()
	c := b.client
	b.mu.Unlock()
	if c == nil || c.Store.ID == nil {
		return ""
	}
	return "+" + c.Store.ID.User
}

func (b *bridge) ensureChatLocked(jid string, isGroup bool) *chatEntry {
	c, ok := b.chats[jid]
	if !ok {
		c = &chatEntry{JID: jid, IsGroup: isGroup}
		b.chats[jid] = c
	}
	if c.Name == "" {
		c.Name = displayJID(jid)
	}
	return c
}

func (b *bridge) ensureChat(jid string, isGroup bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureChatLocked(jid, isGroup)
}

func (b *bridge) setChatProps(jid, name string, isGroup bool) {
	b.mu.Lock()
	c := b.ensureChatLocked(jid, isGroup)
	c.Name = name
	c.IsGroup = isGroup
	b.mu.Unlock()
}

func displayJID(jid string) string {
	user := strings.SplitN(jid, "@", 2)[0]
	user = strings.SplitN(user, ":", 2)[0]
	if strings.HasSuffix(jid, "@g.us") {
		return "Group " + user
	}
	return "+" + user
}

// addMsg inserts a message, deduping by ID. Returns false for duplicates.
func (b *bridge) addMsg(m *msgEntry) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.seen[m.ID] {
		return false
	}
	b.seen[m.ID] = true
	c := b.ensureChatLocked(m.Chat, strings.HasSuffix(m.Chat, "@g.us"))
	list := b.msgs[m.Chat]
	i := len(list)
	for i > 0 && list[i-1].Ts > m.Ts {
		i--
	}
	list = append(list, nil)
	copy(list[i+1:], list[i:])
	list[i] = m
	if len(list) > maxMsgsPerChat {
		dropped := list[:len(list)-maxMsgsPerChat]
		for _, d := range dropped {
			delete(b.seen, d.ID)
		}
		list = list[len(list)-maxMsgsPerChat:]
	}
	b.msgs[m.Chat] = list
	c.LastText = m.Text
	c.LastTs = m.Ts
	if !m.FromMe {
		c.Unread++
	}
	return true
}

func (b *bridge) sortAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for jid, list := range b.msgs {
		sort.SliceStable(list, func(i, j int) bool { return list[i].Ts < list[j].Ts })
		if len(list) > maxMsgsPerChat {
			list = list[len(list)-maxMsgsPerChat:]
			b.msgs[jid] = list
		}
	}
}

// ---------------- persistence ----------------

func (b *bridge) load() {
	chatsPath := filepath.Join(b.dbDir, "chats.json")
	if data, err := os.ReadFile(chatsPath); err == nil {
		var list []*chatEntry
		if json.Unmarshal(data, &list) == nil {
			for _, c := range list {
				if c != nil && c.JID != "" {
					b.chats[c.JID] = c
				}
			}
		}
	}
	msgsPath := filepath.Join(b.dbDir, "msgs.json")
	if data, err := os.ReadFile(msgsPath); err == nil {
		var m map[string][]*msgEntry
		if json.Unmarshal(data, &m) == nil {
			for jid, list := range m {
				b.msgs[jid] = list
				for _, msg := range list {
					if msg != nil && msg.ID != "" {
						b.seen[msg.ID] = true
					}
				}
			}
		}
	}
}

func (b *bridge) scheduleSave() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.scheduleSaveLocked()
}

func (b *bridge) scheduleSaveLocked() {
	if b.saveTimer != nil {
		b.saveTimer.Stop()
	}
	b.saveTimer = time.AfterFunc(time.Second, b.save)
}

func (b *bridge) save() {
	b.mu.Lock()
	chats := make([]*chatEntry, 0, len(b.chats))
	for _, c := range b.chats {
		cp := *c
		chats = append(chats, &cp)
	}
	msgs := b.msgs
	dir := b.dbDir
	b.mu.Unlock()

	if data, err := json.Marshal(chats); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "chats.json.tmp"), data, 0o600)
		_ = os.Rename(filepath.Join(dir, "chats.json.tmp"), filepath.Join(dir, "chats.json"))
	}
	if data, err := json.Marshal(msgs); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "msgs.json.tmp"), data, 0o600)
		_ = os.Rename(filepath.Join(dir, "msgs.json.tmp"), filepath.Join(dir, "msgs.json"))
	}
}

// ---------------- plumbing ----------------

func (b *bridge) emit(v map[string]any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	b.outMu.Lock()
	_, _ = os.Stdout.Write(append(data, '\n'))
	b.outMu.Unlock()
}
