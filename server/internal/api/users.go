package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"mahoujin/server/internal/store"
)

func (a *API) registerUserRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/me", a.handleMe)
	mux.HandleFunc("GET /api/v1/users", a.handleListUsers)
	mux.HandleFunc("POST /api/v1/users", a.handleCreateUser)
	mux.HandleFunc("PATCH /api/v1/users/{id}", editableAccount(a.handleUpdateUser))
	mux.HandleFunc("DELETE /api/v1/users/{id}", editableAccount(a.handleDeleteUser))
	mux.HandleFunc("GET /api/v1/users/{id}/tokens", a.handleListTokens)
	mux.HandleFunc("POST /api/v1/users/{id}/tokens", editableAccount(a.handleIssueToken))
	mux.HandleFunc("DELETE /api/v1/users/{id}/tokens/{tokenId}", editableAccount(a.handleRevokeToken))
}

func editableAccount(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if id == store.AdminID || id == currentUser(r.Context()).ID {
			writeError(w, http.StatusForbidden, "protected_account", "不能修改内置管理员或当前登录的账户")
			return
		}
		next(w, r)
	}
}

func (a *API) handleMe(w http.ResponseWriter, r *http.Request) {
	user, err := a.store.GetUser(r.Context(), currentUser(r.Context()).ID)
	if err != nil {
		a.handleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, user)
}

func (a *API) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := a.store.ListUsers(r.Context())
	if err != nil {
		a.handleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": users})
}

func validateLabel(name *string, field string) error {
	*name = strings.TrimSpace(*name)
	if *name == "" || utf8.RuneCountInString(*name) > 64 || strings.IndexFunc(*name, unicode.IsControl) >= 0 {
		return invalid("%s需要 1–64 个字符，不能包含控制字符", field)
	}
	return nil
}

func validateUserFields(username, role *string) error {
	if role != nil && *role != "admin" && *role != "user" {
		return invalid("角色必须是 admin 或 user")
	}
	if username != nil {
		return validateLabel(username, "用户名")
	}
	return nil
}

func (a *API) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Username  string     `json:"username"`
		Role      string     `json:"role"`
		ExpiresAt *time.Time `json:"expiresAt"`
	}
	input.Role = "user"
	if err := decodeJSON(w, r, &input); err != nil {
		a.handleError(w, err)
		return
	}
	if err := validateUserFields(&input.Username, &input.Role); err != nil {
		a.handleError(w, err)
		return
	}
	user, token, err := a.store.CreateUser(r.Context(), input.Username, input.Role, input.ExpiresAt)
	if err != nil {
		a.handleError(w, err)
		return
	}
	a.logger.Info("已创建用户", "operator", currentUser(r.Context()).ID, "user_id", user.ID, "role", user.Role)
	writeJSON(w, http.StatusCreated, map[string]any{"user": user, "token": token})
}

func (a *API) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Username  *string         `json:"username"`
		Role      *string         `json:"role"`
		Enabled   *bool           `json:"enabled"`
		ExpiresAt json.RawMessage `json:"expiresAt"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		a.handleError(w, err)
		return
	}
	if err := validateUserFields(input.Username, input.Role); err != nil {
		a.handleError(w, err)
		return
	}
	patch := store.UserPatch{Username: input.Username, Role: input.Role, Enabled: input.Enabled, SetExpiry: input.ExpiresAt != nil}
	if patch.SetExpiry && json.Unmarshal(input.ExpiresAt, &patch.ExpiresAt) != nil {
		a.handleError(w, invalid("expiresAt 需要 RFC3339 时间或 null"))
		return
	}
	if patch == (store.UserPatch{}) {
		a.handleError(w, invalid("请指定要修改的字段"))
		return
	}
	user, err := a.store.UpdateUser(r.Context(), r.PathValue("id"), patch)
	if err != nil {
		a.handleError(w, err)
		return
	}
	a.logger.Info("已更新用户", "operator", currentUser(r.Context()).ID, "user_id", user.ID, "role", user.Role, "enabled", user.Enabled)
	writeJSON(w, http.StatusOK, user)
}

func (a *API) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := a.store.DeleteUser(r.Context(), id); err != nil {
		a.handleError(w, err)
		return
	}
	a.logger.Info("已归档用户", "operator", currentUser(r.Context()).ID, "user_id", id)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleListTokens(w http.ResponseWriter, r *http.Request) {
	items, err := a.store.ListTokens(r.Context(), r.PathValue("id"))
	if err != nil {
		a.handleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *API) handleIssueToken(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name  string `json:"name"`
		Reset bool   `json:"reset"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		a.handleError(w, err)
		return
	}
	if err := validateLabel(&input.Name, "Token 名称"); err != nil {
		a.handleError(w, err)
		return
	}
	id := r.PathValue("id")
	token, err := a.store.IssueToken(r.Context(), id, input.Name, input.Reset)
	if err != nil {
		a.handleError(w, err)
		return
	}
	a.logger.Info("已签发个人 Token", "operator", currentUser(r.Context()).ID, "user_id", id, "reset", input.Reset)
	writeJSON(w, http.StatusCreated, map[string]string{"token": token})
}

func (a *API) handleRevokeToken(w http.ResponseWriter, r *http.Request) {
	id, tokenID := r.PathValue("id"), r.PathValue("tokenId")
	if err := a.store.RevokeToken(r.Context(), id, tokenID); err != nil {
		a.handleError(w, err)
		return
	}
	a.logger.Info("已撤销个人 Token", "operator", currentUser(r.Context()).ID, "user_id", id, "token_id", tokenID)
	w.WriteHeader(http.StatusNoContent)
}
