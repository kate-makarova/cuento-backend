package Features

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Events"
	"cuento-backend/src/Services"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

type CurrencyFeature struct {
}

func (CurrencyFeature) Name() string {
	return "Currency"
}

func (CurrencyFeature) Description() string {
	return "Currency feature"
}

func (CurrencyFeature) Key() string {
	return "currency"
}

func (CurrencyFeature) IsActive() bool {
	return false
}

type Currency struct {
	Name string
}

type CurrencyTransactionType int

const (
	CurrencyTransactionIncome CurrencyTransactionType = 1
	CurrencyTransactionSpend  CurrencyTransactionType = -1
)

func (t *CurrencyTransactionType) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		switch s {
		case "income":
			*t = CurrencyTransactionIncome
		case "spend":
			*t = CurrencyTransactionSpend
		default:
			return fmt.Errorf("unknown transaction type: %s", s)
		}
		return nil
	}
	var n int
	if err := json.Unmarshal(data, &n); err != nil {
		return err
	}
	*t = CurrencyTransactionType(n)
	return nil
}

type CurrencyTransactionStatus int

const (
	CurrencyTransactionPending  CurrencyTransactionStatus = 0
	CurrencyTransactionApproved CurrencyTransactionStatus = 1
	CurrencyTransactionRejected CurrencyTransactionStatus = 2
)

type CurrencyIncomeType struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Amount      int    `json:"amount"`
	IsActive    bool   `json:"is_active"`
}

var currencyIncomeTypeMeta = map[string]struct{ Name, Description string }{
	"currency_income_game_post":          {Name: "currency_income_game_post.name", Description: "currency_income_game_post.description"},
	"currency_income_wanted_character":   {Name: "currency_income_wanted_character.name", Description: "currency_income_wanted_character.description"},
	"currency_income_new_character":      {Name: "currency_income_new_character.name", Description: "currency_income_new_character.description"},
	"currency_income_100_general_posts":  {Name: "currency_income_100_general_posts.name", Description: "currency_income_100_general_posts.description"},
	"currency_income_500_general_posts":  {Name: "currency_income_500_general_posts.name", Description: "currency_income_500_general_posts.description"},
	"currency_income_1000_general_posts": {Name: "currency_income_1000_general_posts.name", Description: "currency_income_1000_general_posts.description"},
	"currency_income_100_game_posts":     {Name: "currency_income_100_game_posts.name", Description: "currency_income_100_game_posts.description"},
	"currency_income_500_game_posts":     {Name: "currency_income_500_game_posts.name", Description: "currency_income_500_game_posts.description"},
	"currency_income_1000_game_posts":    {Name: "currency_income_1000_game_posts.name", Description: "currency_income_1000_game_posts.description"},
}

func (CurrencyIncomeType) GetIncomeTypes(db *sql.DB, lang string) []CurrencyIncomeType {
	rows, err := db.Query("SELECT `key`, amount, is_active FROM currency_income_types")
	if err != nil {
		return []CurrencyIncomeType{}
	}
	defer rows.Close()

	localizer := Services.NewLocalizer(db, lang)

	var result []CurrencyIncomeType
	for rows.Next() {
		var t CurrencyIncomeType
		if err := rows.Scan(&t.Key, &t.Amount, &t.IsActive); err != nil {
			continue
		}
		if meta, ok := currencyIncomeTypeMeta[t.Key]; ok {
			t.Name = Services.T(localizer, meta.Name)
			t.Description = Services.T(localizer, meta.Description)
		}
		result = append(result, t)
	}
	return result
}

type CurrencySpendType struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Amount      int    `json:"amount"`
	IsActive    bool   `json:"is_active"`
}

var currencySpendTypeMeta = map[string]struct{ Name, Description string }{
	"currency_spend_auto_archiving_immunity": {Name: "currency_spend_auto_archiving_immunity.name", Description: "currency_spend_auto_archiving_immunity.description"},
}

func (CurrencySpendType) GetSpendTypes(db *sql.DB, lang string) []CurrencySpendType {
	rows, err := db.Query("SELECT `key`, amount, is_active FROM currency_spend_types")
	if err != nil {
		return []CurrencySpendType{}
	}
	defer rows.Close()

	localizer := Services.NewLocalizer(db, lang)

	var result []CurrencySpendType
	for rows.Next() {
		var t CurrencySpendType
		if err := rows.Scan(&t.Key, &t.Amount, &t.IsActive); err != nil {
			continue
		}
		if meta, ok := currencySpendTypeMeta[t.Key]; ok {
			t.Name = Services.T(localizer, meta.Name)
			t.Description = Services.T(localizer, meta.Description)
		}
		result = append(result, t)
	}
	return result
}

func GetCurrencySpendTypesHandler(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	lang := Services.GetUserLanguage(userID, db)
	c.JSON(http.StatusOK, CurrencySpendType{}.GetSpendTypes(db, lang))
}

func GetActiveCurrencySpendTypesHandler(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	lang := Services.GetUserLanguage(userID, db)

	rows, err := db.Query("SELECT `key`, amount FROM currency_spend_types WHERE is_active = true")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get spend types"})
		return
	}
	defer rows.Close()

	localizer := Services.NewLocalizer(db, lang)
	result := []CurrencySpendType{}
	for rows.Next() {
		var t CurrencySpendType
		if err := rows.Scan(&t.Key, &t.Amount); err != nil {
			continue
		}
		t.IsActive = true
		if meta, ok := currencySpendTypeMeta[t.Key]; ok {
			t.Name = Services.T(localizer, meta.Name)
			t.Description = Services.T(localizer, meta.Description)
		}
		result = append(result, t)
	}
	c.JSON(http.StatusOK, result)
}

func UpdateCurrencySpendTypesHandler(c *gin.Context, db *sql.DB) {
	var req []struct {
		Key      string `json:"key" binding:"required"`
		Amount   int    `json:"amount"`
		IsActive bool   `json:"is_active"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body: " + err.Error()})
		return
	}
	for _, item := range req {
		if _, err := db.Exec(
			"UPDATE currency_spend_types SET amount = ?, is_active = ? WHERE `key` = ?",
			item.Amount, item.IsActive, item.Key,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update spend type: " + item.Key})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"message": "Spend types updated"})
}

func IsCurrencyActive(db *sql.DB) bool {
	var isActive bool
	if err := db.QueryRow("SELECT is_active FROM features WHERE `key` = 'currency'").Scan(&isActive); err != nil {
		return false
	}
	return isActive
}

func GetCurrencyIncomeTypesHandler(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	lang := Services.GetUserLanguage(userID, db)
	c.JSON(http.StatusOK, CurrencyIncomeType{}.GetIncomeTypes(db, lang))
}

func GetActiveCurrencyIncomeTypesHandler(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	lang := Services.GetUserLanguage(userID, db)

	rows, err := db.Query("SELECT `key`, amount FROM currency_income_types WHERE is_active = true")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get income types"})
		return
	}
	defer rows.Close()

	localizer := Services.NewLocalizer(db, lang)
	result := []CurrencyIncomeType{}
	for rows.Next() {
		var t CurrencyIncomeType
		if err := rows.Scan(&t.Key, &t.Amount); err != nil {
			continue
		}
		t.IsActive = true
		if meta, ok := currencyIncomeTypeMeta[t.Key]; ok {
			t.Name = Services.T(localizer, meta.Name)
			t.Description = Services.T(localizer, meta.Description)
		}
		result = append(result, t)
	}
	c.JSON(http.StatusOK, result)
}

func GetCurrencySettingsHandler(c *gin.Context, db *sql.DB) {
	var name *string
	var iconURL *string
	err := db.QueryRow("SELECT currency_name, icon_url FROM currency_settings LIMIT 1").Scan(&name, &iconURL)
	if err != nil && err != sql.ErrNoRows {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get currency settings"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"currency_name": name, "icon_url": iconURL})
}

func UpdateCurrencySettingsHandler(c *gin.Context, db *sql.DB) {
	var req struct {
		CurrencyName *string `json:"currency_name"`
		IconURL      *string `json:"icon_url"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body: " + err.Error()})
		return
	}
	if req.CurrencyName == nil && req.IconURL == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "At least one field must be provided"})
		return
	}
	if req.CurrencyName != nil {
		if _, err := db.Exec("UPDATE currency_settings SET currency_name = ?", *req.CurrencyName); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update currency name"})
			return
		}
	}
	if req.IconURL != nil {
		if _, err := db.Exec("UPDATE currency_settings SET icon_url = ?", *req.IconURL); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update currency icon"})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"message": "Currency settings updated"})
}

type CurrencyTransaction struct {
	Id                int                       `json:"id"`
	UserID            int                       `json:"user_id"`
	Type              CurrencyTransactionType   `json:"type"`
	Amount            int                       `json:"amount"`
	Datetime          time.Time                 `json:"datetime"`
	DatetimeLocalized string                    `json:"datetime_localized"`
	Status            CurrencyTransactionStatus `json:"status"`
	IncomeTypeKey     *string                   `json:"income_type_key"`
	Metadata          *json.RawMessage          `json:"metadata"`
}

func GetUserCurrencyTransactionsHandler(c *gin.Context, db *sql.DB) {
	userIDStr := c.Param("user_id")
	userID, err := strconv.Atoi(userIDStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid user_id"})
		return
	}

	pageStr := c.DefaultQuery("page", "1")
	page, err := strconv.Atoi(pageStr)
	if err != nil || page < 1 {
		page = 1
	}
	const perPage = 20
	offset := (page - 1) * perPage

	var total int
	if err := db.QueryRow("SELECT COUNT(*) FROM currency_user_transactions WHERE user_id = ?", userID).Scan(&total); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count transactions"})
		return
	}
	totalPages := (total + perPage - 1) / perPage

	rows, err := db.Query(
		"SELECT id, user_id, type, amount, datetime, status, income_type_key, metadata FROM currency_user_transactions WHERE user_id = ? ORDER BY datetime DESC LIMIT ? OFFSET ?",
		userID, perPage, offset,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch transactions"})
		return
	}
	defer rows.Close()

	items := []CurrencyTransaction{}
	for rows.Next() {
		var t CurrencyTransaction
		if err := rows.Scan(&t.Id, &t.UserID, &t.Type, &t.Amount, &t.Datetime, &t.Status, &t.IncomeTypeKey, &t.Metadata); err != nil {
			continue
		}
		t.DatetimeLocalized = Services.LocalizeTime(c, t.Datetime)
		items = append(items, t)
	}

	currentUserID := Services.GetUserIdFromContext(c)
	canAdd, _ := Services.HasPermission(currentUserID, "/currency/user/:user_id/transactions/add", db)

	c.JSON(http.StatusOK, gin.H{"items": items, "total_pages": totalPages, "can_add": canAdd})
}

func AddUserCurrencyTransactionHandler(c *gin.Context, db *sql.DB) {
	userIDStr := c.Param("user_id")
	userID, err := strconv.Atoi(userIDStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid user_id"})
		return
	}

	var req struct {
		Type          CurrencyTransactionType `json:"type" binding:"required"`
		Amount        int                     `json:"amount" binding:"required"`
		IncomeTypeKey *string                 `json:"income_type_key"`
		Metadata      *json.RawMessage        `json:"metadata"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body: " + err.Error()})
		return
	}
	if req.Type != CurrencyTransactionIncome && req.Type != CurrencyTransactionSpend {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid transaction type"})
		return
	}
	if req.Amount <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Amount must be positive"})
		return
	}
	var note struct {
		Note *string `json:"note"`
	}
	if req.Metadata != nil {
		if err := json.Unmarshal(*req.Metadata, &note); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metadata"})
			return
		}
	}

	incomeTypeKey, err := resolveManualTransactionKey(db, req.Type, req.IncomeTypeKey)
	if errors.Is(err, errUnknownTransactionKey) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check transaction type"})
		return
	}

	tx, err := db.Begin()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to start transaction"})
		return
	}
	defer tx.Rollback()

	delta := req.Amount * int(req.Type)
	_, err = tx.Exec(
		"INSERT INTO currency_user_account (user_id, amount) VALUES (?, ?) ON DUPLICATE KEY UPDATE amount = amount + ?",
		userID, delta, delta,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update currency account"})
		return
	}

	_, err = tx.Exec(
		"INSERT INTO currency_user_transactions (user_id, type, amount, datetime, status, income_type_key, metadata) VALUES (?, ?, ?, NOW(), ?, ?, ?)",
		userID, req.Type, req.Amount, CurrencyTransactionApproved, incomeTypeKey, req.Metadata,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to insert transaction"})
		return
	}

	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to commit transaction"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Transaction added"})

	var newTotal int
	if err := db.QueryRow("SELECT amount FROM currency_user_account WHERE user_id = ?", userID).Scan(&newTotal); err != nil {
		Services.LogDBError(db, "querying currency_user_account", err)
	}

	message := fmt.Sprintf("Your account has been credited with %d", req.Amount)
	if req.Type == CurrencyTransactionSpend {
		message = fmt.Sprintf("%d has been deducted from your account", req.Amount)
	}

	Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
		UserID:  userID,
		Type:    "account_update",
		Message: message,
		Data: Entities.NotificationAccountUpdate{
			IncomeTypeKey: incomeTypeKey,
			Amount:        req.Amount,
			TotalAmount:   newTotal,
			Comment:       note.Note,
		},
	})
}

var errUnknownTransactionKey = errors.New("unknown transaction type key")

// resolveManualTransactionKey returns the key to store for a manually added transaction:
// the chosen income/spend type when it exists for that direction, otherwise the manual key.
func resolveManualTransactionKey(db *sql.DB, txType CurrencyTransactionType, chosen *string) (string, error) {
	if chosen == nil || *chosen == "" {
		if txType == CurrencyTransactionSpend {
			return "currency_spend_manual_transaction", nil
		}
		return "currency_income_manual_transaction", nil
	}

	query := "SELECT COUNT(*) FROM currency_income_types WHERE `key` = ?"
	if txType == CurrencyTransactionSpend {
		query = "SELECT COUNT(*) FROM currency_spend_types WHERE `key` = ?"
	}
	var n int
	if err := db.QueryRow(query, *chosen).Scan(&n); err != nil {
		return "", fmt.Errorf("checking transaction key %q: %w", *chosen, err)
	}
	if n == 0 {
		return "", fmt.Errorf("%w: %s", errUnknownTransactionKey, *chosen)
	}
	return *chosen, nil
}

func GetUserCurrencyAmountHandler(c *gin.Context, db *sql.DB) {
	userID, _ := c.Get("user_id")
	var amount int
	err := db.QueryRow("SELECT amount FROM currency_user_account WHERE user_id = ?", userID).Scan(&amount)
	if err == sql.ErrNoRows {
		c.JSON(http.StatusOK, gin.H{"amount": 0})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get currency amount"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"amount": amount})
}

func UpdateCurrencyIncomeTypesHandler(c *gin.Context, db *sql.DB) {
	var req []struct {
		Key      string `json:"key" binding:"required"`
		Amount   int    `json:"amount"`
		IsActive bool   `json:"is_active"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body: " + err.Error()})
		return
	}
	for _, item := range req {
		if _, err := db.Exec(
			"UPDATE currency_income_types SET amount = ?, is_active = ? WHERE `key` = ?",
			item.Amount, item.IsActive, item.Key,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update income type: " + item.Key})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"message": "Income types updated"})
}
