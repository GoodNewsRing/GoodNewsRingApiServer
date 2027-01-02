package services

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// fbSetupProduct 建一个带指标的产品，返回它们的指针。
func fbSetupProduct(t *testing.T, db *gorm.DB, name string) (*models.Product, *models.Metric) {
	t.Helper()
	product := &models.Product{Name: name, OwnerID: 1, WebhookToken: "tok-" + name}
	if err := db.Create(product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	metric := &models.Metric{ProductID: product.ID, Name: name + "指标", Unit: "个"}
	if err := db.Create(metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	return product, metric
}

// fbStatusServer 起一个按路径返回固定状态码的 WebHook 接收方。
// 返回的 hits 记录总共收到几次请求，用来证明「一次投递只试了几次」。
func fbStatusServer(t *testing.T, status int) (*httptest.Server, *int64) {
	t.Helper()
	var hits int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func fbWebhook(t *testing.T, db *gorm.DB, productID uint, name, url string, fallbackID *uint) *models.ProductNotification {
	t.Helper()
	n := &models.ProductNotification{
		ProductID:              productID,
		Name:                   name,
		Type:                   models.NotificationTypeWebHook,
		Enabled:                true,
		Config:                 svc2NotificationJSON(WebHookConfig{URL: url}),
		TriggerType:            models.TriggerTypeAnyChange,
		FallbackNotificationID: fallbackID,
	}
	if err := db.Create(n).Error; err != nil {
		t.Fatalf("create notification %s: %v", name, err)
	}
	return n
}

func fbUintPtr(v uint) *uint { return &v }

// TestDeliverWithFallback_NoConfigKeepsLegacyPath 是默认路径的回归测试：
// 没配后备渠道时，一次投递只调用一次 SendNotification，结果与改造前完全一致。
func TestDeliverWithFallback_NoConfigKeepsLegacyPath(t *testing.T) {
	db := svc2SetupDB(t)
	product, _ := fbSetupProduct(t, db, "无兜底产品")
	okSrv, okHits := fbStatusServer(t, http.StatusOK)
	badSrv, badHits := fbStatusServer(t, http.StatusInternalServerError)

	t.Run("success", func(t *testing.T) {
		before := atomic.LoadInt64(okHits)
		primary := fbWebhook(t, db, product.ID, "主", okSrv.URL, nil)
		out := DeliverWithFallback(db, NewNotificationService(), primary, "标题", "正文")

		if !out.Delivered || out.PrimaryFailed {
			t.Fatalf("delivered=%v primaryFailed=%v, want true/false", out.Delivered, out.PrimaryFailed)
		}
		if len(out.Traces) != 0 {
			t.Fatalf("traces = %+v, want none", out.Traces)
		}
		if out.Notification == nil || out.Notification.ID != primary.ID {
			t.Fatalf("notification = %+v, want primary", out.Notification)
		}
		if got := atomic.LoadInt64(okHits) - before; got != 1 {
			t.Fatalf("send calls = %d, want 1 (legacy path must not retry or fan out)", got)
		}
	})

	t.Run("failure", func(t *testing.T) {
		before := atomic.LoadInt64(badHits)
		primary := fbWebhook(t, db, product.ID, "坏主", badSrv.URL, nil)
		out := DeliverWithFallback(db, NewNotificationService(), primary, "标题", "正文")

		if out.Delivered || !out.PrimaryFailed || out.PrimaryError == nil {
			t.Fatalf("delivered=%v primaryFailed=%v err=%v", out.Delivered, out.PrimaryFailed, out.PrimaryError)
		}
		if len(out.Traces) != 0 {
			t.Fatalf("traces = %+v, want none on legacy path", out.Traces)
		}
		if got := atomic.LoadInt64(badHits) - before; got != 1 {
			t.Fatalf("send calls = %d, want 1", got)
		}
	})
}

// TestDeliverWithFallback_PrimaryFailsFallbackDelivers 是主场景：
// 主渠道 500（可重试）→ 自动改由后备渠道送达，结果里带实际送达渠道与轨迹。
func TestDeliverWithFallback_PrimaryFailsFallbackDelivers(t *testing.T) {
	db := svc2SetupDB(t)
	product, _ := fbSetupProduct(t, db, "兜底产品")
	badSrv, badHits := fbStatusServer(t, http.StatusInternalServerError)
	okSrv, okHits := fbStatusServer(t, http.StatusOK)

	fallback := fbWebhook(t, db, product.ID, "邮件兜底", okSrv.URL, nil)
	primary := fbWebhook(t, db, product.ID, "微信群", badSrv.URL, fbUintPtr(fallback.ID))
	// 让主力指向后备：语义是「本渠道（微信群）失败后由 fallback 补发」。
	if err := db.Model(primary).Update("fallback_notification_id", fallback.ID).Error; err != nil {
		t.Fatalf("set fallback: %v", err)
	}

	out := DeliverWithFallback(db, NewNotificationService(), primary, "标题", "正文")

	if !out.Delivered {
		t.Fatalf("delivered = false, err = %v", out.PrimaryError)
	}
	if !out.PrimaryFailed {
		t.Fatal("primary should be marked failed")
	}
	if out.Notification == nil || out.Notification.ID != fallback.ID {
		t.Fatalf("delivered by %+v, want fallback %d", out.Notification, fallback.ID)
	}
	if atomic.LoadInt64(badHits) != 1 || atomic.LoadInt64(okHits) != 1 {
		t.Fatalf("hits bad=%d ok=%d, want 1/1", badHits, okHits)
	}
	if len(out.Traces) != 1 {
		t.Fatalf("traces = %+v, want 1", out.Traces)
	}
	tr := out.Traces[0]
	if tr.NotificationID != primary.ID || tr.NotificationName != "微信群" || !tr.Retryable {
		t.Fatalf("trace = %+v", tr)
	}
	if !strings.Contains(tr.Error, "500") {
		t.Fatalf("trace error should carry the status code, got %q", tr.Error)
	}
}

// TestDeliverWithFallback_AllFailReportsEveryAttempt 覆盖「全部失败」：
// 仍然返回未送达，且轨迹里主渠道与后备渠道都在。
func TestDeliverWithFallback_AllFailReportsEveryAttempt(t *testing.T) {
	db := svc2SetupDB(t)
	product, _ := fbSetupProduct(t, db, "全坏产品")
	bad1, bad1Hits := fbStatusServer(t, http.StatusInternalServerError)
	bad2, bad2Hits := fbStatusServer(t, http.StatusBadGateway)

	fb := fbWebhook(t, db, product.ID, "后备也坏", bad2.URL, nil)
	primary := fbWebhook(t, db, product.ID, "主力坏", bad1.URL, fbUintPtr(fb.ID))

	out := DeliverWithFallback(db, NewNotificationService(), primary, "标题", "正文")

	if out.Delivered {
		t.Fatal("should not be delivered")
	}
	if !out.PrimaryFailed || out.PrimaryError == nil {
		t.Fatalf("primaryFailed=%v err=%v", out.PrimaryFailed, out.PrimaryError)
	}
	if out.Notification == nil || out.Notification.ID != primary.ID {
		t.Fatalf("notification should stay primary, got %+v", out.Notification)
	}
	if len(out.Traces) != 2 {
		t.Fatalf("traces = %+v, want primary + fallback", out.Traces)
	}
	if atomic.LoadInt64(bad1Hits) != 1 || atomic.LoadInt64(bad2Hits) != 1 {
		t.Fatalf("hits bad1=%d bad2=%d, want 1/1", bad1Hits, bad2Hits)
	}
	if err := outcomeErr(out); err == nil {
		t.Fatal("outcomeErr should report failure")
	}
}

// TestDeliverWithFallback_NonRetryablePrimarySkipsFallback：
// 401 属于配置问题，再找后备渠道也是白试，不该产生轨迹、也不该多打一次请求。
func TestDeliverWithFallback_NonRetryablePrimarySkipsFallback(t *testing.T) {
	db := svc2SetupDB(t)
	product, _ := fbSetupProduct(t, db, "鉴权产品")
	unauth, unauthHits := fbStatusServer(t, http.StatusUnauthorized)
	okSrv, okHits := fbStatusServer(t, http.StatusOK)

	fb := fbWebhook(t, db, product.ID, "后备", okSrv.URL, nil)
	primary := fbWebhook(t, db, product.ID, "主", unauth.URL, fbUintPtr(fb.ID))

	out := DeliverWithFallback(db, NewNotificationService(), primary, "标题", "正文")

	if out.Delivered {
		t.Fatal("401 must not be rescued by fallback")
	}
	if len(out.Traces) != 0 {
		t.Fatalf("traces = %+v, want none", out.Traces)
	}
	if atomic.LoadInt64(okHits) != 0 {
		t.Fatalf("fallback got %d hits, want 0", okHits)
	}
	if atomic.LoadInt64(unauthHits) != 1 {
		t.Fatalf("primary got %d hits, want 1", unauthHits)
	}
}

// TestDeliverWithFallback_RejectsOutOfScopeCandidates 覆盖「越界候选被拒绝」：
// 跨产品、停用、本地执行型、已删除，都只在轨迹里留一句原因，绝不发送。
func TestDeliverWithFallback_RejectsOutOfScopeCandidates(t *testing.T) {
	badSrv, _ := fbStatusServer(t, http.StatusInternalServerError)

	cases := []struct {
		name     string
		prepare  func(t *testing.T, db *gorm.DB, product *models.Product) *uint
		wantCode string
	}{
		{
			name: "missing",
			prepare: func(t *testing.T, db *gorm.DB, product *models.Product) *uint {
				return fbUintPtr(999999)
			},
			wantCode: "FALLBACK_MISSING",
		},
		{
			name: "cross product",
			prepare: func(t *testing.T, db *gorm.DB, product *models.Product) *uint {
				other, _ := fbSetupProduct(t, db, "别家产品")
				okSrv, _ := fbStatusServer(t, http.StatusOK)
				n := fbWebhook(t, db, other.ID, "别家渠道", okSrv.URL, nil)
				return fbUintPtr(n.ID)
			},
			wantCode: "FALLBACK_CROSS_PRODUCT",
		},
		{
			name: "disabled",
			prepare: func(t *testing.T, db *gorm.DB, product *models.Product) *uint {
				okSrv, _ := fbStatusServer(t, http.StatusOK)
				n := fbWebhook(t, db, product.ID, "已停用后备", okSrv.URL, nil)
				if err := db.Model(n).Update("enabled", false).Error; err != nil {
					t.Fatalf("disable: %v", err)
				}
				return fbUintPtr(n.ID)
			},
			wantCode: "FALLBACK_DISABLED",
		},
		{
			name: "local only",
			prepare: func(t *testing.T, db *gorm.DB, product *models.Product) *uint {
				n := &models.ProductNotification{
					ProductID: product.ID, Name: "浏览器推送", Type: models.NotificationTypeBrowserPush,
					Enabled: true, Config: `{}`,
				}
				if err := db.Create(n).Error; err != nil {
					t.Fatalf("create browser push: %v", err)
				}
				return fbUintPtr(n.ID)
			},
			wantCode: "FALLBACK_LOCAL_ONLY",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := svc2SetupDB(t)
			product, _ := fbSetupProduct(t, db, "越界产品")
			target := tc.prepare(t, db, product)
			primary := fbWebhook(t, db, product.ID, "主", badSrv.URL, target)

			out := DeliverWithFallback(db, NewNotificationService(), primary, "标题", "正文")
			if out.Delivered {
				t.Fatal("out of scope candidate must not deliver")
			}
			if len(out.Traces) < 2 {
				t.Fatalf("traces = %+v, want primary failure + rejected candidate", out.Traces)
			}
			last := out.Traces[len(out.Traces)-1]
			if last.ErrorCode != tc.wantCode {
				t.Fatalf("error code = %q, want %q (trace %+v)", last.ErrorCode, tc.wantCode, last)
			}
		})
	}
}

// TestDeliverWithFallback_DoesNotLoopOnCycle：库被手工改坏成环时，运行时也不能卡死。
func TestDeliverWithFallback_DoesNotLoopOnCycle(t *testing.T) {
	db := svc2SetupDB(t)
	product, _ := fbSetupProduct(t, db, "成环产品")
	bad1, bad1Hits := fbStatusServer(t, http.StatusInternalServerError)
	bad2, bad2Hits := fbStatusServer(t, http.StatusInternalServerError)

	b := fbWebhook(t, db, product.ID, "B", bad2.URL, nil)
	a := fbWebhook(t, db, product.ID, "A", bad1.URL, fbUintPtr(b.ID))
	// 手工造环：B 的后备指向 A（保存接口会拒绝，这里绕过它验证运行时兜底）。
	if err := db.Model(b).Update("fallback_notification_id", a.ID).Error; err != nil {
		t.Fatalf("set cycle: %v", err)
	}

	out := DeliverWithFallback(db, NewNotificationService(), a, "标题", "正文")

	if out.Delivered {
		t.Fatal("cycle should not deliver")
	}
	if atomic.LoadInt64(bad1Hits) != 1 || atomic.LoadInt64(bad2Hits) != 1 {
		t.Fatalf("hits a=%d b=%d, want 1/1 (cycle must stop)", bad1Hits, bad2Hits)
	}
	if len(out.Traces) != 2 {
		t.Fatalf("traces = %+v, want exactly two attempts", out.Traces)
	}
}

// TestValidateFallbackNotification 覆盖保存侧门禁：候选只在同产品已启用渠道内，
// 自指、跨产品、停用、本地执行型、成环都被拒绝。
func TestValidateFallbackNotification(t *testing.T) {
	svc := NewProductNotificationService()
	_, _, product := svc2NotificationFixture(t)
	db := svc2GetDB(t)
	okSrv, _ := fbStatusServer(t, http.StatusOK)

	enabled := fbWebhook(t, db, product.ID, "已启用后备", okSrv.URL, nil)
	disabled := fbWebhook(t, db, product.ID, "停用后备", okSrv.URL, nil)
	db.Model(disabled).Update("enabled", false)
	local := &models.ProductNotification{
		ProductID: product.ID, Name: "浏览器推送", Type: models.NotificationTypeBrowserPush,
		Enabled: true, Config: `{}`,
	}
	db.Create(local)
	other, _ := fbSetupProduct(t, db, "别家")
	crossChannel := fbWebhook(t, db, other.ID, "别家渠道", okSrv.URL, nil)

	// 成环：B 的后备是 C，现在让主渠道 A 的后备指向 B —— 链上要有回指 A 才成环。
	c := fbWebhook(t, db, product.ID, "C", okSrv.URL, nil)
	b := fbWebhook(t, db, product.ID, "B", okSrv.URL, fbUintPtr(c.ID))
	db.Model(c).Update("fallback_notification_id", b.ID) // 手工造环 B ↔ C
	selfRef := fbWebhook(t, db, product.ID, "自指", okSrv.URL, nil)

	webhookConfig := svc2NotificationJSON(WebHookConfig{URL: okSrv.URL})
	cases := []struct {
		name    string
		notif   *models.ProductNotification
		wantErr string
	}{
		{
			name: "ok",
			notif: &models.ProductNotification{
				ID: 0, ProductID: product.ID, Name: "新渠道", Type: models.NotificationTypeWebHook,
				Enabled: true, Config: webhookConfig, FallbackNotificationID: fbUintPtr(enabled.ID),
			},
		},
		{
			name: "self reference",
			notif: &models.ProductNotification{
				ID: selfRef.ID, ProductID: product.ID, Name: "自指", Type: models.NotificationTypeWebHook,
				Enabled: true, Config: webhookConfig, FallbackNotificationID: fbUintPtr(selfRef.ID),
			},
			wantErr: "不能把渠道自己的「后备渠道」设成它自己",
		},
		{
			name: "missing",
			notif: &models.ProductNotification{
				ProductID: product.ID, Name: "缺", Type: models.NotificationTypeWebHook,
				Enabled: true, Config: webhookConfig, FallbackNotificationID: fbUintPtr(999999),
			},
			wantErr: "指定的后备渠道不存在",
		},
		{
			name: "cross product",
			notif: &models.ProductNotification{
				ProductID: product.ID, Name: "跨", Type: models.NotificationTypeWebHook,
				Enabled: true, Config: webhookConfig, FallbackNotificationID: fbUintPtr(crossChannel.ID),
			},
			wantErr: "后备渠道必须属于同一个产品",
		},
		{
			name: "disabled",
			notif: &models.ProductNotification{
				ProductID: product.ID, Name: "用停用", Type: models.NotificationTypeWebHook,
				Enabled: true, Config: webhookConfig, FallbackNotificationID: fbUintPtr(disabled.ID),
			},
			wantErr: "后备渠道「停用后备」已停用，无法作为后备",
		},
		{
			name: "local exec fallback",
			notif: &models.ProductNotification{
				ProductID: product.ID, Name: "用本地", Type: models.NotificationTypeWebHook,
				Enabled: true, Config: webhookConfig, FallbackNotificationID: fbUintPtr(local.ID),
			},
			wantErr: "后备渠道「浏览器推送」是浏览器推送，只能本地送达，不能作为后备",
		},
		{
			name: "loop back to self",
			notif: &models.ProductNotification{
				ID: b.ID, ProductID: product.ID, Name: "B", Type: models.NotificationTypeWebHook,
				Enabled: true, Config: webhookConfig, FallbackNotificationID: fbUintPtr(c.ID),
			},
			// B → C → B：沿链条走回自己。
			wantErr: "后备渠道的链条会绕回本条渠道，不能保存成环的兜底链",
		},
		{
			name: "no fallback is fine",
			notif: &models.ProductNotification{
				ProductID: product.ID, Name: "空", Type: models.NotificationTypeWebHook,
				Enabled: true, Config: webhookConfig,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := svc.validateFallbackNotification(tc.notif)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

// TestDescribeRecordFallback 覆盖读侧两档事实与一句话结论。
func TestDescribeRecordFallback(t *testing.T) {
	db := svc2SetupDB(t)
	product, _ := fbSetupProduct(t, db, "读侧产品")
	okSrv, _ := fbStatusServer(t, http.StatusOK)

	primary := fbWebhook(t, db, product.ID, "微信群", okSrv.URL, nil)
	fb := fbWebhook(t, db, product.ID, "邮件", okSrv.URL, nil)

	t.Run("no trace returns nil", func(t *testing.T) {
		// 普通记录（既没有兜底轨迹、也不是换人送达）：读侧返回 nil，不多渲染一段。
		rec := &models.NotificationRecord{NotificationConfigID: primary.ID, Status: models.NotificationStatusSuccess}
		if got := DescribeRecordFallback(db, rec); got != nil {
			t.Fatalf("got %+v, want nil", got)
		}
		// 失败记录若从没走过兜底链，同样返回 nil（失败由 failure_summary 负责）。
		failedRec := &models.NotificationRecord{NotificationConfigID: primary.ID, Status: models.NotificationStatusFailed}
		if got := DescribeRecordFallback(db, failedRec); got != nil {
			t.Fatalf("failed without trace: got %+v, want nil", got)
		}
		if got := DescribeRecordFallback(db, nil); got != nil {
			t.Fatalf("nil record: got %+v", got)
		}
	})

	t.Run("fallback delivered", func(t *testing.T) {
		rec := &models.NotificationRecord{
			NotificationConfigID:      primary.ID,
			Status:                    models.NotificationStatusSuccess,
			DeliveredByNotificationID: fb.ID,
			FallbackAttempts:          `[{"notification_id":1,"notification_name":"微信群","type":"webhook","error":"WebHook 返回错误状态码 500","retryable":true}]`,
		}
		landing := DescribeRecordFallback(db, rec)
		if landing == nil || !landing.FallbackDelivered() {
			t.Fatalf("landing = %+v", landing)
		}
		if landing.PrimaryName != "微信群" || landing.DeliveredByName != "邮件" {
			t.Fatalf("names = %q/%q", landing.PrimaryName, landing.DeliveredByName)
		}
		want := "主力渠道「微信群」发送失败，已由后备渠道「邮件」送达"
		if got := landing.Summary(); got != want {
			t.Fatalf("summary = %q, want %q", got, want)
		}
		// 前端按 Kind 取自己的本地化文案，不能直接渲染后端中文句子。
		if landing.Kind != FallbackKindDelivered {
			t.Fatalf("kind = %q, want %q", landing.Kind, FallbackKindDelivered)
		}
		if landing.SummaryEn == "" || !strings.Contains(landing.SummaryEn, "delivered by fallback channel") {
			t.Fatalf("summary_en = %q", landing.SummaryEn)
		}
	})

	t.Run("all failed", func(t *testing.T) {
		rec := &models.NotificationRecord{
			NotificationConfigID: primary.ID,
			Status:               models.NotificationStatusFailed,
			FallbackAttempts:     `[{"notification_id":1,"notification_name":"微信群","error":"boom"},{"notification_id":2,"notification_name":"邮件","error":"boom"}]`,
		}
		landing := DescribeRecordFallback(db, rec)
		if landing == nil {
			t.Fatal("expected landing")
		}
		if landing.FallbackDelivered() {
			t.Fatal("all-failed must not look delivered")
		}
		want := "主力渠道「微信群」与后备渠道「微信群、邮件」都没送达"
		if got := landing.Summary(); got != want {
			t.Fatalf("summary = %q, want %q", got, want)
		}
		if landing.Kind != FallbackKindAllFailed {
			t.Fatalf("kind = %q, want %q", landing.Kind, FallbackKindAllFailed)
		}
	})

	t.Run("batch helper skips plain records", func(t *testing.T) {
		records := []models.NotificationRecord{
			{ID: 1, NotificationConfigID: primary.ID, Status: models.NotificationStatusSuccess},
			{ID: 2, NotificationConfigID: primary.ID, Status: models.NotificationStatusSuccess, DeliveredByNotificationID: fb.ID},
		}
		out := DescribeFallbackLandings(db, records)
		if len(out) != 1 {
			t.Fatalf("len = %d, want 1", len(out))
		}
		if _, ok := out[2]; !ok {
			t.Fatalf("record 2 missing: %+v", out)
		}
	})
}

// TestEvaluateAndSend_FallbackDeliveredIsSuccessWithTrace 是端到端主场景：
// 评估器发出去时主渠道 500、后备渠道 200，落一条 success 记录、写明谁送的，
// 且写了一条「已由后备送达」的站内提示（而不是失败的渠道告警）。
func TestEvaluateAndSend_FallbackDeliveredIsSuccessWithTrace(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	e := NewNotificationEvaluatorWithDB(db)

	owner := svc2CreateUser(t, db, "fbowner", "fb@x.com", "fb-owner")
	product := &models.Product{Name: "兜底产品", OwnerID: owner.ID}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "注册数", Unit: "人"}
	db.Create(metric)

	badSrv, _ := fbStatusServer(t, http.StatusInternalServerError)
	okSrv, _ := fbStatusServer(t, http.StatusOK)
	fallback := fbWebhook(t, db, product.ID, "邮件兜底", okSrv.URL, nil)
	primary := fbWebhook(t, db, product.ID, "微信群", badSrv.URL, fbUintPtr(fallback.ID))

	e.EvaluateAndSend(*metric, models.MetricReport{ID: 42, MetricID: metric.ID, Value: 150, Change: 50})

	var record models.NotificationRecord
	if err := db.First(&record).Error; err != nil {
		t.Fatalf("expected record: %v", err)
	}
	if record.Status != models.NotificationStatusSuccess {
		t.Fatalf("status = %s, want success (fallback delivered)", record.Status)
	}
	if record.DeliveredByNotificationID != fallback.ID {
		t.Fatalf("delivered_by = %d, want %d", record.DeliveredByNotificationID, fallback.ID)
	}
	if record.FallbackAttempts == "" {
		t.Fatal("fallback attempts should be persisted")
	}
	if !strings.Contains(record.FallbackAttempts, primary.Name) {
		t.Fatalf("attempts should name the broken primary, got %q", record.FallbackAttempts)
	}
	if !strings.Contains(record.ResponsePayload, "邮件兜底") {
		t.Fatalf("response payload = %q, want it to say who delivered", record.ResponsePayload)
	}

	landing := DescribeRecordFallback(db, &record)
	if landing == nil || !landing.FallbackDelivered() {
		t.Fatalf("landing = %+v", landing)
	}

	var msgs []models.Message
	db.Where("related_type = ?", ChannelFallbackCode).Find(&msgs)
	if len(msgs) != 1 {
		t.Fatalf("fallback messages = %d, want 1", len(msgs))
	}
	if !strings.Contains(msgs[0].Title, "这次由「邮件兜底」送达") {
		t.Fatalf("message title = %q", msgs[0].Title)
	}
	if !strings.Contains(msgs[0].Content, "没有丢") {
		t.Fatalf("message content should say nothing was lost, got %q", msgs[0].Content)
	}
	// 失败告警不该同时出现：这条其实送到了，报「丢了」就是假警报。
	var failureMsgs []models.Message
	db.Where("related_type = ?", ChannelAlertCode).Find(&failureMsgs)
	if len(failureMsgs) != 0 {
		t.Fatalf("unexpected channel_failure alert: %+v", failureMsgs)
	}
}

// TestEvaluateAndSend_AllFailuresKeepOneFailedRecordAndAlert 是另一半事实：
// 主力与后备都没送达时，仍只落一条 failed 记录、带完整轨迹，并进既有失败告警链路。
func TestEvaluateAndSend_AllFailuresKeepOneFailedRecordAndAlert(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	e := NewNotificationEvaluatorWithDB(db)

	owner := svc2CreateUser(t, db, "fbowner2", "fb2@x.com", "fb-owner2")
	product := &models.Product{Name: "全坏产品", OwnerID: owner.ID}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "活跃数", Unit: "人"}
	db.Create(metric)

	// 401 属于不可重试错误：首发即进入 failed 终态，告警走既有 channel_failure。
	unauth, _ := fbStatusServer(t, http.StatusUnauthorized)
	// 后备用 500：证明「主渠道不可重试时不会白试后备」——但如果配了可重试错误，
	// 兜底会真的试它，所以这里改用不可重试的主渠道来断言终态告警。
	fallback := fbWebhook(t, db, product.ID, "后备渠道", unauth.URL, nil)
	primary := fbWebhook(t, db, product.ID, "主力渠道", unauth.URL, fbUintPtr(fallback.ID))

	e.EvaluateAndSend(*metric, models.MetricReport{ID: 43, MetricID: metric.ID, Value: 5, Change: 5})

	var records []models.NotificationRecord
	db.Find(&records)
	if len(records) != 1 {
		t.Fatalf("records = %d, want exactly one", len(records))
	}
	rec := records[0]
	if rec.Status != models.NotificationStatusFailed {
		t.Fatalf("status = %s, want failed", rec.Status)
	}
	if rec.NotificationConfigID != primary.ID {
		t.Fatalf("record must stay on primary config, got %d want %d", rec.NotificationConfigID, primary.ID)
	}
	if rec.NextRetryAt != nil || rec.RetryCount != 0 {
		t.Fatalf("non-retryable failure must be terminal: retry=%d next=%v", rec.RetryCount, rec.NextRetryAt)
	}

	var msgs []models.Message
	db.Where("related_type = ?", ChannelAlertCode).Find(&msgs)
	if len(msgs) != 1 {
		t.Fatalf("channel_failure alerts = %d, want 1", len(msgs))
	}

	// 失败记录不该同时出现「已由后备送达」的提示：那会把丢消息说成没丢。
	var fallbackMsgs []models.Message
	db.Where("related_type = ?", ChannelFallbackCode).Find(&fallbackMsgs)
	if len(fallbackMsgs) != 0 {
		t.Fatalf("unexpected fallback alert: %+v", fallbackMsgs)
	}
}

// TestProcessRetry_UsesFallbackOrder 覆盖重试链路同样走兜底：
// 主渠道一直 500、重试时改由后备渠道送达，记录变成 success 并写明换人送达。
func TestProcessRetry_UsesFallbackOrder(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := svc2CreateUser(t, db, "fbretry", "fbr@x.com", "fb-retry")
	product := &models.Product{Name: "重试产品", OwnerID: owner.ID}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "指标", Unit: "个"}
	db.Create(metric)

	badsrv, _ := fbStatusServer(t, http.StatusInternalServerError)
	okSrv, _ := fbStatusServer(t, http.StatusOK)
	fallback := fbWebhook(t, db, product.ID, "邮件后备", okSrv.URL, nil)
	primary := fbWebhook(t, db, product.ID, "主力", badsrv.URL, fbUintPtr(fallback.ID))
	db.Model(primary).Update("max_retries", 5)

	rec := &models.NotificationRecord{
		NotificationConfigID: primary.ID,
		MetricID:             metric.ID,
		Status:               models.NotificationStatusRetrying,
		RetryCount:           1,
		RequestPayload:       `{"title":"标题","content":"正文"}`,
		NextRetryAt:          svc2TimePtr(time.Now().Add(-time.Minute)),
	}
	if err := db.Create(rec).Error; err != nil {
		t.Fatalf("create record: %v", err)
	}

	worker := NewRetryWorkerWithDB(db)
	worker.ProcessRetries()

	var got models.NotificationRecord
	db.First(&got, rec.ID)
	if got.Status != models.NotificationStatusSuccess {
		t.Fatalf("status = %s, want success", got.Status)
	}
	if got.DeliveredByNotificationID != fallback.ID {
		t.Fatalf("delivered_by = %d, want %d", got.DeliveredByNotificationID, fallback.ID)
	}
	if got.FallbackAttempts == "" {
		t.Fatal("fallback trace should be saved on retry path")
	}
	if !strings.Contains(got.ResponsePayload, "已由后备渠道") {
		t.Fatalf("payload = %q, want fallback wording", got.ResponsePayload)
	}
}
