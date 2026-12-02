package router_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"arch-labs/pkg/chat"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"arch-labs/internal/facade/router"
	"arch-labs/test/mocks"
)

func TestFacadeConvertsRequestAndMapsError(t *testing.T) {
	backend := mocks.NewMockController(gomock.NewController(t))
	backend.EXPECT().Execute(gomock.AssignableToTypeOf(context.Background()), chat.Command{Op: "send", Token: "session-token", Text: "hello"}).Return(chat.Result{}, chat.Fail(chat.Conflict, "Session conflict"))
	handler := router.New(backend)
	request := httptest.NewRequest(http.MethodPost, "/messages", strings.NewReader(`{"text":"hello"}`))
	request.AddCookie(&http.Cookie{Name: "JSESSIONID", Value: "session-token"})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusConflict, response.Code)
	require.JSONEq(t, `{"error":"Session conflict"}`, response.Body.String())
}
func TestFacadeRejectsInvalidInputBeforeService(t *testing.T) {
	backend := mocks.NewMockController(gomock.NewController(t))
	handler := router.New(backend)
	request := httptest.NewRequest(http.MethodPost, "/connect", strings.NewReader(`{"username":false}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusBadRequest, response.Code)
}
