package webui

import (
	"context"
	"encoding/gob"
	"fmt"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	"github.com/kluctl/kluctl/v2/pkg/k8s"
	"golang.org/x/oauth2"
	"net/http"
	"net/url"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"strings"
	"time"
)

type AuthConfig struct {
	AuthEnabled    bool
	AuthSecretName string
	AuthSecretKey  string

	StaticLoginEnabled    bool
	StaticLoginSecretName string
	StaticAdminSecretKey  string
	StaticViewerSecretKey string

	AdminRbacUser  string
	ViewerRbacUser string

	OidcIssuerUrl        string
	OidcDisplayName      string
	OidcClientId         string
	OidcClientSecretName string
	OidcClientSecretKey  string
	OidcRedirectUrl      string
	OidcScopes           []string
	OidcParams           []string
	OidcUserClaim        string
	OidcGroupClaim       string
	OidcAdminsGroups     []string
	OidcViewersGroups    []string

	LogoutUrl         string
	LogoutReturnParam string
}

type login struct {
	Username string `form:"username" json:"username" binding:"required"`
	Password string `form:"password" json:"password" binding:"required"`
}

type authHandler struct {
	ctx context.Context

	serverClient        client.Client
	controllerNamespace string

	authConfig  AuthConfig
	rootPath    string
	logsEnabled bool

	authSecret     []byte
	adminPassword  string
	viewerPassword string

	oidcProvider       *oidc.Provider
	oidcProviderClaims map[string]any
	oauth2Config       *oauth2.Config
}

type User struct {
	Username string `json:"username"`
	IsAdmin  bool   `json:"isAdmin"`
}

func newAuthHandler(ctx context.Context, serverClient client.Client, controllerNamespace string, authConfig AuthConfig) (*authHandler, error) {
	ret := &authHandler{
		ctx:                 ctx,
		authConfig:          authConfig,
		serverClient:        serverClient,
		controllerNamespace: controllerNamespace,
	}

	if serverClient == nil {
		if authConfig.AuthEnabled {
			return nil, fmt.Errorf("serverClient can't be nil when auth is enabled")
		}
		return ret, nil
	}

	x, err := ret.getSecret(authConfig.AuthSecretName, authConfig.AuthSecretKey, true)
	if err != nil {
		return nil, err
	}
	ret.authSecret = []byte(x)

	if authConfig.StaticLoginEnabled {
		x, err = ret.getSecret(authConfig.StaticLoginSecretName, authConfig.StaticAdminSecretKey, true)
		if err != nil {
			return nil, err
		}
		ret.adminPassword = x

		x, err = ret.getSecret(authConfig.StaticLoginSecretName, authConfig.StaticViewerSecretKey, true)
		if err != nil {
			return nil, err
		}
		ret.viewerPassword = x
	}

	err = ret.setupOidcProvider(ctx)
	if err != nil {
		return nil, err
	}

	return ret, nil
}

func webUIRoot(prefix string) string {
	prefix = strings.Trim(prefix, "/")
	if prefix == "" {
		return "/"
	}
	return "/" + prefix + "/"
}

func (s *authHandler) setupRoutes(router *gin.RouterGroup, logsEnabled bool) error {
	s.rootPath = webUIRoot(router.BasePath())
	s.logsEnabled = logsEnabled
	gob.Register(map[string]interface{}{})
	gob.Register(oidcTokenInfo{})
	gob.Register(time.Time{})

	router.Use(sessions.Sessions("auth-session", newSessionStore(s.authSecret, s.rootPath)))

	router.GET("/auth/info", s.authInfoHandler)

	if s.authConfig.StaticLoginEnabled {
		router.POST("/auth/staticLogin", s.staticLoginHandler)
	}

	if s.oidcProvider != nil {
		router.GET("/auth/login", s.oidcLoginHandler)
		router.GET("/auth/callback", s.oidcCallbackHandler)
	}

	router.GET("/auth/user", s.authHandler, s.userHandler)
	router.GET("/auth/logout", s.logoutHandler)

	return nil
}

type AuthInfo struct {
	AuthEnabled        bool `json:"authEnabled"`
	StaticLoginEnabled bool `json:"staticLoginEnabled"`

	OidcEnabled     bool   `json:"oidcEnabled"`
	OidcDisplayName string `json:"oidcName,omitempty"`
}

func (s *authHandler) authInfoHandler(c *gin.Context) {
	info := AuthInfo{
		AuthEnabled:        s.authConfig.AuthEnabled,
		StaticLoginEnabled: s.authConfig.StaticLoginEnabled,
		OidcEnabled:        s.authConfig.OidcIssuerUrl != "",
		OidcDisplayName:    s.authConfig.OidcDisplayName,
	}
	c.JSON(http.StatusOK, struct {
		AuthInfo
		LogsEnabled bool `json:"logsEnabled"`
	}{AuthInfo: info, LogsEnabled: s.logsEnabled})
}

func (s *authHandler) logoutHandler(c *gin.Context) {
	session := sessions.Default(c)
	session.Clear()
	if err := session.Save(); err != nil {
		c.String(http.StatusInternalServerError, err.Error())
		return
	}

	redirectUrl, err := s.buildLogoutRedirect(c)
	if err != nil {
		c.String(http.StatusInternalServerError, err.Error())
		return
	}

	c.Redirect(http.StatusTemporaryRedirect, redirectUrl)
}

func (s *authHandler) buildLogoutRedirect(c *gin.Context) (string, error) {
	redirectUrl := s.authConfig.LogoutUrl

	params := url.Values{}
	if redirectUrl == "" {
		redirectUrl = s.rootPath
	} else {
		if s.authConfig.LogoutReturnParam != "" {
			// the react app is passing this value
			returnUrl := c.Request.URL.Query().Get("returnUrl")
			if returnUrl != "" {
				params.Set(s.authConfig.LogoutReturnParam, returnUrl)
			}
		}
	}

	if len(params) != 0 {
		x, err := url.Parse(redirectUrl)
		if err != nil {
			return "", err
		}
		for k, v := range x.Query() {
			for _, v2 := range v {
				params.Add(k, v2)
			}
		}
		x.RawQuery = params.Encode()
		redirectUrl = x.String()
	}

	return redirectUrl, nil
}

func (s *authHandler) getUser(c *gin.Context) *User {
	if !s.authConfig.AuthEnabled {
		// auth is disabled, so all requests are done as admin
		return s.getAdminUser("admin")
	}

	user := s.getStaticUserFromSession(c)
	if user != nil {
		return user
	}

	user, err := s.getUserFromOidcTokenInfo(c, true)
	if err != nil {
		return nil
	}
	if user != nil {
		return user
	}

	return nil
}

func (s *authHandler) getRbacUser(user *User) string {
	if !s.authConfig.AuthEnabled {
		return "" // Local WebUI requests use the credentials of the selected kubeconfig context.
	}
	if user.IsAdmin {
		return s.authConfig.AdminRbacUser
	} else {
		return s.authConfig.ViewerRbacUser
	}
}

func (s *authHandler) authHandler(c *gin.Context) {
	if !s.authConfig.AuthEnabled {
		return
	}
	if s.getUser(c) == nil {
		c.AbortWithStatus(http.StatusUnauthorized)
	}
}

func (s *authHandler) userHandler(c *gin.Context) {
	user := s.getUser(c)
	c.JSON(http.StatusOK, user)
}

func (s *authHandler) getSecret(secretName string, secretKey string, allowGenerate bool) (string, error) {
	if s.serverClient == nil {
		return "", fmt.Errorf("no serverClient set")
	}
	if allowGenerate {
		return k8s.GetOrGenerateSingleSecret(s.ctx, s.serverClient, secretName, s.controllerNamespace, secretKey, "kluctl-webui")
	} else {
		return k8s.GetSingleSecret(s.ctx, s.serverClient, secretName, s.controllerNamespace, secretKey)
	}
}
