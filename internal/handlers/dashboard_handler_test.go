package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/leanovate/gopter"
	"github.com/leanovate/gopter/gen"
	"github.com/leanovate/gopter/prop"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// setupTestDB creates an in-memory SQLite database for testing
func setupTestDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	// Migrate the schema
	err = db.AutoMigrate(
		&models.User{},
		&models.Product{},
		&models.ProductMember{},
		&models.Metric{},
		&models.MetricReport{},
	)
	if err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	// Set the global database.DB for services to use
	database.DB = db

	return db
}

// Unit test: Verify product_created activities return "activity.productCreated"
func TestProductCreatedTranslationKey(t *testing.T) {
	setupTestDB(t)
	
	// Create test user
	user := models.User{
		Email:    "test@example.com",
		Username: "testuser",
	}
	database.DB.Create(&user)

	// Create test product
	product := models.Product{
		Name:        "Test Product",
		Description: "Test Description",
		OwnerID:     user.ID,
		CreatedAt:   time.Now(),
	}
	database.DB.Create(&product)
	
	handler := NewDashboardHandler()
	activities, err := handler.getRecentActivity(user.ID)
	
	if err != nil {
		t.Fatalf("getRecentActivity failed: %v", err)
	}

	// Find product_created activity
	found := false
	for _, activity := range activities {
		if activity.Type == "product_created" {
			found = true
			if activity.Title != "activity.productCreated" {
				t.Errorf("expected Title to be 'activity.productCreated', got '%s'", activity.Title)
			}
		}
	}

	if !found {
		t.Error("expected to find product_created activity")
	}
}

// Unit test: Verify metric_created activities return "activity.metricCreated"
func TestMetricCreatedTranslationKey(t *testing.T) {
	setupTestDB(t)
	
	// Create test user
	user := models.User{
		Email:    "test@example.com",
		Username: "testuser",
	}
	database.DB.Create(&user)

	// Create test product
	product := models.Product{
		Name:        "Test Product",
		Description: "Test Description",
		OwnerID:     user.ID,
	}
	database.DB.Create(&product)

	// Create test metric
	metric := models.Metric{
		Name:        "Test Metric",
		Description: "Test Metric Description",
		ProductID:   product.ID,
		Type:        "custom",
		CreatedAt:   time.Now(),
	}
	database.DB.Create(&metric)
	
	handler := NewDashboardHandler()
	activities, err := handler.getRecentActivity(user.ID)
	
	if err != nil {
		t.Fatalf("getRecentActivity failed: %v", err)
	}

	// Find metric_created activity
	found := false
	for _, activity := range activities {
		if activity.Type == "metric_created" {
			found = true
			if activity.Title != "activity.metricCreated" {
				t.Errorf("expected Title to be 'activity.metricCreated', got '%s'", activity.Title)
			}
		}
	}

	if !found {
		t.Error("expected to find metric_created activity")
	}
}

// Unit test: Verify metric_reported activities return "activity.metricReported"
func TestMetricReportedTranslationKey(t *testing.T) {
	setupTestDB(t)
	
	// Create test user
	user := models.User{
		Email:    "test@example.com",
		Username: "testuser",
	}
	database.DB.Create(&user)

	// Create test product
	product := models.Product{
		Name:        "Test Product",
		Description: "Test Description",
		OwnerID:     user.ID,
	}
	database.DB.Create(&product)

	// Create test metric
	metric := models.Metric{
		Name:      "Test Metric",
		ProductID: product.ID,
		Type:      "custom",
	}
	database.DB.Create(&metric)

	// Create test metric report
	report := models.MetricReport{
		MetricID:  metric.ID,
		ProductID: product.ID,
		UserID:    user.ID,
		Value:     100.0,
		Message:   "Test report",
		CreatedAt: time.Now(),
	}
	database.DB.Create(&report)
	
	handler := NewDashboardHandler()
	activities, err := handler.getRecentActivity(user.ID)
	
	if err != nil {
		t.Fatalf("getRecentActivity failed: %v", err)
	}

	// Find metric_reported activity
	found := false
	for _, activity := range activities {
		if activity.Type == "metric_reported" {
			found = true
			if activity.Title != "activity.metricReported" {
				t.Errorf("expected Title to be 'activity.metricReported', got '%s'", activity.Title)
			}
		}
	}

	if !found {
		t.Error("expected to find metric_reported activity")
	}
}

// Feature: backend-activity-i18n, Property 1: Backend Translation Key Generation
// *For any* activity type (product_created, metric_created, metric_reported), when the backend
// generates an activity message, the Title field should contain the corresponding translation key
// in the format "activity.{activityType}CamelCase"
// **Validates: Requirements 1.1, 1.2, 1.3**
func TestBackendTranslationKeyGeneration(t *testing.T) {
	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = 100

	properties := gopter.NewProperties(parameters)

	// Property: All activity types follow the translation key pattern
	properties.Property("all activity types use correct translation key format", prop.ForAll(
		func(activityTypeIdx int) bool {
			setupTestDB(t)

			// Define activity types and their expected translation keys
			activityTypes := []struct {
				activityType     string
				expectedKey      string
				setupFunc        func(userID uint) error
			}{
				{
					activityType: "product_created",
					expectedKey:  "activity.productCreated",
					setupFunc: func(userID uint) error {
						product := models.Product{
							Name:      "Test Product",
							OwnerID:   userID,
							CreatedAt: time.Now(),
						}
						return database.DB.Create(&product).Error
					},
				},
				{
					activityType: "metric_created",
					expectedKey:  "activity.metricCreated",
					setupFunc: func(userID uint) error {
						product := models.Product{
							Name:    "Test Product",
							OwnerID: userID,
						}
						if err := database.DB.Create(&product).Error; err != nil {
							return err
						}
						metric := models.Metric{
							Name:      "Test Metric",
							ProductID: product.ID,
							Type:      "custom",
							CreatedAt: time.Now(),
						}
						return database.DB.Create(&metric).Error
					},
				},
				{
					activityType: "metric_reported",
					expectedKey:  "activity.metricReported",
					setupFunc: func(userID uint) error {
						product := models.Product{
							Name:    "Test Product",
							OwnerID: userID,
						}
						if err := database.DB.Create(&product).Error; err != nil {
							return err
						}
						metric := models.Metric{
							Name:      "Test Metric",
							ProductID: product.ID,
							Type:      "custom",
						}
						if err := database.DB.Create(&metric).Error; err != nil {
							return err
						}
						report := models.MetricReport{
							MetricID:  metric.ID,
							ProductID: product.ID,
							UserID:    userID,
							Value:     100.0,
							CreatedAt: time.Now(),
						}
						return database.DB.Create(&report).Error
					},
				},
			}

			// Select activity type based on index
			activityConfig := activityTypes[activityTypeIdx%len(activityTypes)]

			// Create test user
			user := models.User{
				Email:    "test@example.com",
				Username: "testuser",
			}
			if err := database.DB.Create(&user).Error; err != nil {
				return false
			}

			// Setup activity data
			if err := activityConfig.setupFunc(user.ID); err != nil {
				return false
			}

			// Get activities
			handler := NewDashboardHandler()
			activities, err := handler.getRecentActivity(user.ID)
			if err != nil {
				return false
			}

			// Verify the activity has the correct translation key
			for _, activity := range activities {
				if activity.Type == activityConfig.activityType {
					// Check that the title matches the expected translation key pattern
					if activity.Title != activityConfig.expectedKey {
						return false
					}
					// Check that the key follows the pattern "activity.{camelCase}"
					if !strings.HasPrefix(activity.Title, "activity.") {
						return false
					}
					return true
				}
			}

			return false
		},
		gen.IntRange(0, 100),
	))

	properties.TestingRun(t)
}

// Feature: backend-activity-i18n, Property 2: API Structure Preservation
// *For any* activity message returned by the backend, the JSON structure should contain
// all required fields (id, type, title, description, product_name, created_at) with correct types
// **Validates: Requirements 1.4, 1.5, 4.1, 4.2, 4.3**
func TestAPIStructurePreservation(t *testing.T) {
	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = 100

	properties := gopter.NewProperties(parameters)

	// Property: All activity messages have the required fields
	properties.Property("all activity messages contain required fields with correct types", prop.ForAll(
		func(activityTypeIdx int) bool {
			setupTestDB(t)

			// Create test user
			user := models.User{
				Email:    "test@example.com",
				Username: "testuser",
			}
			if err := database.DB.Create(&user).Error; err != nil {
				return false
			}

			// Create test product
			product := models.Product{
				Name:        "Test Product",
				Description: "Test Description",
				OwnerID:     user.ID,
				CreatedAt:   time.Now(),
			}
			if err := database.DB.Create(&product).Error; err != nil {
				return false
			}

			// Create test metric
			metric := models.Metric{
				Name:        "Test Metric",
				Description: "Test Metric Description",
				ProductID:   product.ID,
				Type:        "custom",
				CreatedAt:   time.Now(),
			}
			if err := database.DB.Create(&metric).Error; err != nil {
				return false
			}

			// Create test metric report
			report := models.MetricReport{
				MetricID:  metric.ID,
				ProductID: product.ID,
				UserID:    user.ID,
				Value:     100.0,
				Message:   "Test report",
				CreatedAt: time.Now(),
			}
			if err := database.DB.Create(&report).Error; err != nil {
				return false
			}

			// Get activities
			handler := NewDashboardHandler()
			activities, err := handler.getRecentActivity(user.ID)
			if err != nil {
				return false
			}

			// Verify all activities have the required fields
			for _, activity := range activities {
				// Check that ID is non-zero (uint type)
				if activity.ID == 0 {
					return false
				}

				// Check that Type is non-empty (string type)
				if activity.Type == "" {
					return false
				}

				// Check that Title is non-empty (string type)
				if activity.Title == "" {
					return false
				}

				// Description can be empty but must be a string (no check needed for type)
				// ProductName can be empty but must be a string (no check needed for type)

				// Check that CreatedAt is not zero (time.Time type)
				if activity.CreatedAt.IsZero() {
					return false
				}

				// Verify the structure matches the expected RecentActivityItem
				// This is implicitly checked by the type system, but we verify key fields
				if activity.Type != "product_created" &&
					activity.Type != "metric_created" &&
					activity.Type != "metric_reported" {
					return false
				}
			}

			return len(activities) > 0
		},
		gen.IntRange(0, 100),
	))

	properties.TestingRun(t)
}
