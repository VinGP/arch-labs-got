package router

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"arch-labs/pkg/chat"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	httpSwagger "github.com/swaggo/http-swagger"

	_ "arch-labs/docs/swagger"
)

type ConnectRequest struct {
	Username string `json:"username" example:"alice"`
	Room     string `json:"room,omitempty" example:"default"`
}
type MessageRequest struct {
	Text string `json:"text" example:"Hello"`
}
type NotificationsRequest struct {
	Enabled bool `json:"enabled"`
}
type ErrorResponse struct {
	Error string `json:"error"`
}
type DisconnectResponse struct {
	Disconnected int `json:"disconnected"`
}

type Handler struct {
	Controller   chat.Controller
	PollTimeout  time.Duration
	SecureCookie bool
	Registry     *prometheus.Registry
	engine       *gin.Engine
	requests     *prometheus.CounterVec
	duration     *prometheus.HistogramVec
}

func New(controller chat.Controller) *Handler {
	h := &Handler{
		Controller: controller, PollTimeout: 25 * time.Second, Registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "facade_requests_total", Help: "External HTTP commands"}, []string{"operation"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "chat_http_request_duration_seconds", Help: "HTTP command duration excluding long polling"}, []string{"operation"}),
	}
	h.Registry.MustRegister(h.requests, h.duration)
	h.engine = gin.New()
	h.engine.Use(gin.CustomRecovery(func(c *gin.Context, _ any) { c.AbortWithStatusJSON(500, ErrorResponse{"Internal server error"}) }))
	h.engine.Use(h.measure)
	h.engine.HandleMethodNotAllowed = true
	h.engine.NoRoute(func(c *gin.Context) { c.JSON(404, ErrorResponse{"Unknown path"}) })
	h.engine.NoMethod(func(c *gin.Context) {
		allowed := "POST"
		switch c.Request.URL.Path {
		case "/notifications":
			allowed = "GET, PUT"
		case "/users", "/history":
			allowed = "GET"
		}
		c.Header("Allow", allowed)
		c.JSON(405, ErrorResponse{"Method not allowed"})
	})
	h.engine.GET("/swagger/*any", gin.WrapH(httpSwagger.Handler(httpSwagger.URL("/swagger/doc.json"))))
	h.engine.POST("/connect", h.connect)
	authenticated := h.engine.Group("/", h.authenticate)
	authenticated.POST("/messages", h.send)
	authenticated.PUT("/notifications", h.notifications)
	authenticated.GET("/notifications", h.poll)
	authenticated.GET("/history", h.history)
	authenticated.GET("/users", h.user)
	authenticated.POST("/disconnect", h.disconnect)
	authenticated.POST("/disconnect-all", h.disconnectAll)
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.engine.ServeHTTP(w, r) }
func (h *Handler) Metrics() http.Handler {
	return promhttp.HandlerFor(h.Registry, promhttp.HandlerOpts{})
}
func (h *Handler) measure(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	operation := c.FullPath()
	if operation == "" {
		operation = "unknown"
	}
	start := time.Now()
	c.Next()
	if strings.HasPrefix(operation, "/swagger/") || (operation == "/notifications" && c.Request.Method == "GET") {
		return
	}
	h.requests.WithLabelValues(strings.TrimPrefix(operation, "/")).Inc()
	h.duration.WithLabelValues(strings.TrimPrefix(operation, "/")).Observe(time.Since(start).Seconds())
}
func (h *Handler) authenticate(c *gin.Context) {
	token, err := c.Cookie("JSESSIONID")
	if err != nil || strings.TrimSpace(token) == "" || len(token) > 256 {
		c.AbortWithStatusJSON(401, ErrorResponse{"Connect first"})
		return
	}
	c.Set("token", token)
}
func (h *Handler) cookie(c *gin.Context, token string, remove bool) {
	age := 0
	if remove {
		age = -1
	}
	http.SetCookie(c.Writer, &http.Cookie{Name: "JSESSIONID", Value: token, Path: "/", HttpOnly: true, Secure: h.SecureCookie, SameSite: http.SameSiteLaxMode, MaxAge: age})
}

// @Summary Подключиться к чату
// @Tags chat
// @Accept json
// @Produce json
// @Param request body ConnectRequest true "Имя пользователя и чат"
// @Success 201 {object} chat.UserState
// @Failure 400,409,413,503 {object} ErrorResponse
// @Router /connect [post]
func (h *Handler) connect(c *gin.Context) {
	fields, err := body(c)
	if err != nil {
		respondError(c, err)
		return
	}
	name, err := text(fields, "username")
	if err != nil {
		respondError(c, err)
		return
	}
	room := ""
	if _, exists := fields["room"]; exists {
		room, err = text(fields, "room")
		if err != nil || len(room) > 128 {
			c.JSON(400, ErrorResponse{"room must contain 1..128 bytes"})
			return
		}
	}
	if token, cookieErr := c.Cookie("JSESSIONID"); cookieErr == nil {
		if token == "" || len(token) > 256 {
			c.JSON(401, ErrorResponse{"Connect first"})
			return
		}
		_, err = h.Controller.Execute(c.Request.Context(), chat.Command{Op: "username", Token: token})
		if err == nil {
			c.JSON(409, ErrorResponse{"Session is already connected"})
			return
		}
		if chat.ErrorCode(err) != chat.Unauthorized {
			respondError(c, err)
			return
		}
	}
	out, err := h.Controller.Execute(c.Request.Context(), chat.Command{Op: "connect", Room: room, Username: name})
	if err != nil {
		respondError(c, err)
		return
	}
	h.cookie(c, out.Token, false)
	c.JSON(201, out.User)
}

// @Summary Отправить сообщение
// @Tags chat
// @Security Session
// @Accept json
// @Param request body MessageRequest true "Message"
// @Success 204
// @Failure 400,401,409,413,503 {object} ErrorResponse
// @Router /messages [post]
func (h *Handler) send(c *gin.Context) {
	fields, err := body(c)
	if err != nil {
		respondError(c, err)
		return
	}
	value, err := text(fields, "text")
	if err != nil {
		respondError(c, err)
		return
	}
	if _, ok := h.execute(c, chat.Command{Op: "send", Text: value}); ok {
		c.Status(204)
	}
}

// @Summary Настроить уведомления
// @Tags chat
// @Security Session
// @Accept json
// @Param request body NotificationsRequest true "Настройка уведомлений"
// @Success 204
// @Failure 400,401,503 {object} ErrorResponse
// @Router /notifications [put]
func (h *Handler) notifications(c *gin.Context) {
	fields, err := body(c)
	if err != nil {
		respondError(c, err)
		return
	}
	enabled, ok := fields["enabled"].(bool)
	if !ok {
		c.JSON(400, ErrorResponse{"enabled must be boolean"})
		return
	}
	if _, ok = h.execute(c, chat.Command{Op: "notifications", Enabled: enabled}); ok {
		c.Status(204)
	}
}

// @Summary Ожидать уведомления до 25 секунд
// @Tags chat
// @Security Session
// @Produce json
// @Success 200 {array} chat.Message
// @Success 204
// @Failure 401,409,503 {object} ErrorResponse
// @Router /notifications [get]
func (h *Handler) poll(c *gin.Context) {
	out, ok := h.execute(c, chat.Command{Op: "poll", Timeout: h.PollTimeout})
	if !ok {
		return
	}
	if len(out.Messages) == 0 {
		c.Status(204)
		return
	}
	c.JSON(200, out.Messages)
}

// @Summary Получить историю при выключенных уведомлениях
// @Tags chat
// @Security Session
// @Produce json
// @Success 200 {array} chat.Message
// @Failure 401,409,503 {object} ErrorResponse
// @Router /history [get]
func (h *Handler) history(c *gin.Context) {
	out, ok := h.execute(c, chat.Command{Op: "history"})
	if !ok {
		return
	}
	if out.Messages == nil {
		out.Messages = []chat.Message{}
	}
	c.JSON(200, out.Messages)
}

// @Summary Получить состояние пользователя
// @Tags chat
// @Security Session
// @Produce json
// @Param username query string true "Username"
// @Success 200 {object} chat.UserState
// @Failure 400,401,404,503 {object} ErrorResponse
// @Router /users [get]
func (h *Handler) user(c *gin.Context) {
	name := c.Query("username")
	if strings.TrimSpace(name) == "" {
		c.JSON(400, ErrorResponse{"username must not be blank"})
		return
	}
	if out, ok := h.execute(c, chat.Command{Op: "user", Username: name}); ok {
		c.JSON(200, out.User)
	}
}

// @Summary Выйти из чата
// @Tags chat
// @Security Session
// @Success 204
// @Failure 401,503 {object} ErrorResponse
// @Router /disconnect [post]
func (h *Handler) disconnect(c *gin.Context) {
	if _, ok := h.execute(c, chat.Command{Op: "disconnect"}); ok {
		h.cookie(c, "", true)
		c.Status(204)
	}
}

// @Summary Выйти из всех чатов
// @Tags chat
// @Security Session
// @Produce json
// @Success 200 {object} DisconnectResponse
// @Failure 401,503 {object} ErrorResponse
// @Router /disconnect-all [post]
func (h *Handler) disconnectAll(c *gin.Context) {
	if out, ok := h.execute(c, chat.Command{Op: "disconnectAll"}); ok {
		h.cookie(c, "", true)
		c.JSON(200, DisconnectResponse{out.Count})
	}
}

func (h *Handler) execute(c *gin.Context, q chat.Command) (chat.Result, bool) {
	q.Token = c.GetString("token")
	out, err := h.Controller.Execute(c.Request.Context(), q)
	if err != nil {
		respondError(c, err)
		return chat.Result{}, false
	}
	return out, true
}
func body(c *gin.Context) (map[string]any, error) {
	data, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 64*1024))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			return nil, chat.Fail(413, "Request body is too large")
		}
		return nil, chat.Fail(chat.Invalid, "Cannot read request body")
	}
	var out map[string]any
	if err = json.Unmarshal(data, &out); err != nil || out == nil {
		return nil, chat.Fail(chat.Invalid, "Expected JSON object")
	}
	return out, nil
}
func text(fields map[string]any, key string) (string, error) {
	value, ok := fields[key].(string)
	if !ok || strings.TrimSpace(value) == "" {
		return "", chat.Fail(chat.Invalid, key+" must be a nonblank string")
	}
	return value, nil
}
func respondError(c *gin.Context, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		c.JSON(504, ErrorResponse{"Controller timeout"})
		return
	}
	code := int(chat.ErrorCode(err))
	message := err.Error()
	if code == 500 {
		message = "Internal server error"
	}
	c.JSON(code, ErrorResponse{message})
}
