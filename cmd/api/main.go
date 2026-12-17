package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"apis.iuqt/internal/cache"
	"apis.iuqt/internal/config"
	"apis.iuqt/internal/database"
	"apis.iuqt/internal/mail"
	"apis.iuqt/internal/middleware"
	authhandler "apis.iuqt/internal/modules/auth/handler"
	"apis.iuqt/internal/modules/auth/otp"
	authrepo "apis.iuqt/internal/modules/auth/repository"
	authservice "apis.iuqt/internal/modules/auth/service"
	"apis.iuqt/internal/modules/auth/token"
	chatmod "apis.iuqt/internal/modules/chat"
	chathandler "apis.iuqt/internal/modules/chat/handler"
	chatrepo "apis.iuqt/internal/modules/chat/repository"
	chatservice "apis.iuqt/internal/modules/chat/service"
	countrieshandler "apis.iuqt/internal/modules/countries/handler"
	deviceshandler "apis.iuqt/internal/modules/devices/handler"
	devicesrepo "apis.iuqt/internal/modules/devices/repository"
	devicesservice "apis.iuqt/internal/modules/devices/service"
	friendshandler "apis.iuqt/internal/modules/friends/handler"
	friendsrepo "apis.iuqt/internal/modules/friends/repository"
	friendsservice "apis.iuqt/internal/modules/friends/service"
	"apis.iuqt/internal/modules/live"
	livehandler "apis.iuqt/internal/modules/live/handler"
	livelivekit "apis.iuqt/internal/modules/live/livekit"
	"apis.iuqt/internal/modules/live/notify"
	liverepo "apis.iuqt/internal/modules/live/repository"
	liveservice "apis.iuqt/internal/modules/live/service"
	mediahandler "apis.iuqt/internal/modules/media/handler"
	mediarepo "apis.iuqt/internal/modules/media/repository"
	mediaservice "apis.iuqt/internal/modules/media/service"
	mediastorage "apis.iuqt/internal/modules/media/storage"
	"apis.iuqt/internal/modules/regions"
	usershandler "apis.iuqt/internal/modules/users/handler"
	usersservice "apis.iuqt/internal/modules/users/service"
	"apis.iuqt/internal/presence"
	"apis.iuqt/internal/realtime"
	"apis.iuqt/internal/routes"
	appws "apis.iuqt/internal/websocket"

	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "IUQT API failed: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	fmt.Printf("IUQT API starting (env=%s region=%s)\n", cfg.AppEnv, cfg.Region)

	connectCtx, connectCancel := context.WithTimeout(ctx, 15*time.Second)
	defer connectCancel()

	mongoDB, err := database.Connect(connectCtx, cfg)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer func() {
		disconnectCtx, disconnectCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer disconnectCancel()
		if err := mongoDB.Disconnect(disconnectCtx); err != nil {
			fmt.Fprintf(os.Stderr, "mongo disconnect error: %v\n", err)
			return
		}
		fmt.Println("MongoDB disconnected")
	}()

	fmt.Printf("MongoDB connected (database=%s)\n", cfg.MongoDB)

	if cfg.ServerInstanceID == "" {
		cfg.ServerInstanceID = uuid.NewString()
	}

	var presenceTracker presence.Tracker = presence.Noop{}
	redisClient, err := cache.Connect(connectCtx, cfg)
	if err != nil {
		// Presence is best-effort; local WebSocket delivery still works without Redis.
		fmt.Printf("Redis unavailable (%v); using local-only presence\n", err)
	} else {
		defer func() {
			if err := redisClient.Close(); err != nil {
				fmt.Fprintf(os.Stderr, "redis close error: %v\n", err)
			}
		}()
		presenceTracker = presence.New(redisClient.Client, presence.Config{TTL: cfg.PresenceTTL})
		fmt.Printf("Redis connected (addr=%s instance=%s presence_ttl=%s heartbeat=%s)\n",
			cfg.RedisAddr, cfg.ServerInstanceID, cfg.PresenceTTL, cfg.PresenceHeartbeat)
	}

	repo := authrepo.New(mongoDB.Database)
	friendsRepo := friendsrepo.New(mongoDB.Database)
	chatRepo := chatrepo.New(mongoDB.Database, friendsRepo)
	mediaRepo := mediarepo.New(mongoDB.Database)
	callsRepo := liverepo.New(mongoDB.Database)
	devicesRepo := devicesrepo.New(mongoDB.Database)
	indexCtx, indexCancel := context.WithTimeout(ctx, 45*time.Second)
	defer indexCancel()
	if err := repo.EnsureIndexes(indexCtx); err != nil {
		return fmt.Errorf("auth indexes: %w", err)
	}
	if err := friendsRepo.EnsureIndexes(indexCtx); err != nil {
		return fmt.Errorf("friends indexes: %w", err)
	}
	if err := chatRepo.EnsureIndexes(indexCtx); err != nil {
		return fmt.Errorf("chat indexes: %w", err)
	}
	if err := mediaRepo.EnsureIndexes(indexCtx); err != nil {
		return fmt.Errorf("media indexes: %w", err)
	}
	if err := callsRepo.EnsureIndexes(indexCtx); err != nil {
		return fmt.Errorf("calls indexes: %w", err)
	}
	if err := devicesRepo.EnsureIndexes(indexCtx); err != nil {
		return fmt.Errorf("devices indexes: %w", err)
	}
	pendingPushStore := notify.NewPendingDeliveryStore(mongoDB.Database)
	if err := pendingPushStore.EnsureIndexes(indexCtx); err != nil {
		return fmt.Errorf("push delivery indexes: %w", err)
	}

	otpProvider := otp.NewFixedProvider(cfg.DevPhoneOTP)
	tokenManager := token.NewManager(token.Config{
		AccessSecret:  cfg.JWTAccessSecret,
		RefreshSecret: cfg.JWTRefreshSecret,
		AccessTTL:     cfg.JWTAccessTTL,
		RefreshTTL:    cfg.JWTRefreshTTL,
	})
	regionMapper := regions.NewMapper(regions.DefaultMapping(), cfg.CountryRegionMap)
	mailer := mail.NewSMTPSender(mail.Config{
		Host:     cfg.SMTPHost,
		Port:     cfg.SMTPPort,
		Username: cfg.SMTPUser,
		Password: cfg.SMTPPassword,
		From:     cfg.EmailFrom,
	})
	if mailer.Configured() {
		fmt.Println("Email SMTP configured")
	} else {
		fmt.Printf("Email SMTP not fully configured (missing: %v)\n", mailer.MissingEnv())
	}
	svc := authservice.New(repo, otpProvider, tokenManager, regionMapper, mailer, authservice.EmailLimits{
		CodeTTL:        cfg.EmailCodeTTL,
		MaxAttempts:    cfg.EmailCodeMaxAttempts,
		ResendMax:      cfg.EmailResendMax,
		ResendCooldown: cfg.EmailResendCooldown,
		LogCodes:       cfg.AppEnv == "development",
	})
	authHTTP := authhandler.New(svc, tokenManager)
	// Single-session: access JWTs must match a live refresh session.
	middleware.SetSessionChecker(repo.IsSessionActive)
	friendsSvc := friendsservice.New(friendsRepo, repo)
	friendsHTTP := friendshandler.New(friendsSvc, tokenManager)
	chatHub := appws.NewHubWithPresence(appws.HubOptions{
		Presence:   presenceTracker,
		InstanceID: cfg.ServerInstanceID,
		Heartbeat:  cfg.PresenceHeartbeat,
	})
	onlineStatus := &appws.OnlineStatus{Hub: chatHub, Presence: presenceTracker}
	localMediaStore, err := mediastorage.NewLocal(cfg.MediaUploadDir)
	if err != nil {
		return fmt.Errorf("media storage: %w", err)
	}
	mediaSvc := mediaservice.New(mediaRepo, localMediaStore, mediaservice.Config{
		MaxUploadBytes: cfg.MediaMaxUploadBytes,
		Access:         chatRepo,
	})
	mediaHTTP := mediahandler.New(mediaSvc, tokenManager)
	usersSvc := usersservice.New(repo, mediaSvc)
	usersHTTP := usershandler.New(usersSvc, tokenManager, cfg.MediaMaxUploadBytes)

	chatSvc := chatservice.New(chatRepo, repo, onlineStatus, mediaRepo, friendsRepo)
	svc.SetSelfConversationBootstrapper(chatSvc)
	chatHub.SetPresenceObserver(appws.NewPresenceFanout(repo, friendsRepo, chatHub))
	chatHTTP := chathandler.New(chatSvc, tokenManager, chatHub)
	social := realtime.NewSocial(func(userID bson.ObjectID, eventType string, data any) {
		env, err := appws.NewDataEnvelope(eventType, data)
		if err != nil {
			fmt.Printf("realtime encode %s: %v\n", eventType, err)
			return
		}
		payload, err := appws.EncodeEnvelope(env)
		if err != nil {
			fmt.Printf("realtime encode %s: %v\n", eventType, err)
			return
		}
		chatHub.SendToUser(userID, payload)
	}, friendsRepo, repo, chatRepo)
	friendsHTTP.SetRealtime(social)
	usersHTTP.SetRealtime(social)
	fmt.Printf("Media local storage ready (dir=%s max_upload_bytes=%d)\n", cfg.MediaUploadDir, cfg.MediaMaxUploadBytes)

	var mediaRoom liveservice.MediaRoom
	if cfg.LiveKitConfigured() {
		lkClient, err := livelivekit.New(livelivekit.Config{
			URL: cfg.LiveKitURL, APIKey: cfg.LiveKitAPIKey, APISecret: cfg.LiveKitAPISecret, TokenTTL: cfg.LiveKitTokenTTL,
		})
		if err != nil {
			return fmt.Errorf("livekit client: %w", err)
		}
		mediaRoom = lkClient
		fmt.Println("LiveKit client configured")
	} else {
		fmt.Println("LiveKit not configured (set LIVEKIT_URL, LIVEKIT_API_KEY, LIVEKIT_API_SECRET); call start will return 502")
	}

	pushSender, pushStatus, pushNote, pushErr := notify.NewPushSender(notify.JPushConfig{
		AppKey:         cfg.JPushAppKey,
		MasterSecret:   cfg.JPushMasterSecret,
		APNsProduction: cfg.JPushAPNsProduction,
		CallbackURL:    cfg.JPushCallbackURL,
		Required:       cfg.JPushRequired,
	}, notify.RepoTokenSource{Repo: devicesRepo})
	fmt.Println(pushNote)
	if pushErr != nil {
		return fmt.Errorf("push provider: %w", pushErr)
	}
	chatHTTP.SetPush(pushSender)
	social.SetPush(pushSender)

	deliveryTracker := &notify.DeliveryTracker{
		Store:    pendingPushStore,
		Status:   pushStatus,
		Marker:   chatHTTP.DeliveryMarker(),
		Notifier: chatHTTP,
	}
	pushFallback := &notify.PushFallbackScheduler{
		Push:     pushSender,
		Delivery: deliveryTracker,
		Delay:    notify.DefaultPushFallbackDelay,
	}
	deliveryTracker.Fallback = pushFallback
	chatHTTP.SetDeliveryTracker(deliveryTracker)
	chatHTTP.SetPushFallback(pushFallback)
	notify.StartDeliveryPoller(ctx, deliveryTracker, 15*time.Second)
	if cfg.JPushCallbackURL != "" {
		fmt.Printf("JPush delivery callback enabled (%s)\n", cfg.JPushCallbackURL)
	}

	authHTTP.SetSessionReplacedHook(func(userID bson.ObjectID, activeSessionID string) {
		env, err := appws.NewDataEnvelope(appws.EventSessionReplaced, map[string]any{
			"reason":     "login_elsewhere",
			"session_id": activeSessionID,
		})
		if err != nil {
			return
		}
		payload, err := appws.EncodeEnvelope(env)
		if err != nil {
			return
		}
		chatHub.ReplaceUserSessions(userID, payload)
		notify.Async(pushSender, []bson.ObjectID{userID}, notify.PushPayload{
			Type: notify.TypeSessionReplaced,
		})
	})

	callSvc := liveservice.New(callsRepo, repo, friendsRepo, chatRepo, mediaRoom, liveservice.Options{
		RingTimeout:     cfg.CallRingTimeout,
		TokenTTL:        cfg.LiveKitTokenTTL,
		DisconnectGrace: cfg.CallDisconnectGrace,
		WS:              notify.HubBridge{Hub: chatHub},
		Push:            pushSender,
	})
	live.StartRingSweeper(ctx, callSvc, 5*time.Second)
	chatmod.StartPinSweeper(ctx, chatSvc, 30*time.Second, chatHTTP.NotifyPinExpired)
	liveHTTP := livehandler.New(callSvc, tokenManager)

	devicesSvc := devicesservice.New(devicesRepo)
	devicesHTTP := deviceshandler.New(devicesSvc, tokenManager)

	countriesHTTP := countrieshandler.New()

	mux := http.NewServeMux()
	routes.Register(mux, authHTTP, usersHTTP, friendsHTTP, chatHTTP, mediaHTTP, liveHTTP, devicesHTTP, countriesHTTP)
	(&notify.CallbackHandler{
		Tracker: deliveryTracker,
		AppKey:  cfg.JPushAppKey,
		Secret:  cfg.JPushMasterSecret,
	}).RegisterRoutes(mux)

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           middleware.CORS(mux),
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		fmt.Printf("HTTP listening on %s\n", cfg.HTTPAddr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		fmt.Println("Shutting down...")
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("http shutdown: %w", err)
		}
		return nil
	case err := <-errCh:
		if err != nil {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	}
}
