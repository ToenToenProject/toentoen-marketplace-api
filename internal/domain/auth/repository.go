package auth

import (
	"errors"
	"strings"
	"time"
	"toentoen-backend/internal/domain/shared/kychelper"
	"toentoen-backend/internal/domain/shared/models"
	"toentoen-backend/pkg/utils"

	"gorm.io/gorm"
)

// ErrAmbiguousAccount is returned when an identifier is registered across multiple roles
// and the request does not specify a target role.
var ErrAmbiguousAccount = errors.New("Email/nomor ini terdaftar di lebih dari satu akun (Pelanggan, Pemilik Toko, atau Admin). Sertakan parameter role (customer, owner, atau business_admin) untuk melanjutkan.")

type AuthRepository interface {
	CreateAccountWithProfile(account *models.Account, role string, ownerID ...string) error
	UpdateAccountStatus(accountID string, status string) error
	UpdateEmailVerified(accountID string, verifiedAt time.Time, newStatus string) error
	UpdatePhoneVerified(accountID string, verifiedAt time.Time, newStatus string) error
	// FindByIdentifier searches for an account within a role group by email, phone, or username.
	// If roleGroup is empty and multiple accounts match, ErrAmbiguousAccount is returned.
	FindByIdentifier(identifier string, roleGroup string) (*models.Account, error)
	// FindAllByIdentifier retrieves all accounts matching an email, phone, or username across role groups.
	FindAllByIdentifier(identifier string, roleGroup ...string) ([]*models.Account, error)
	FindByID(id string) (*models.Account, error)
	Update(account *models.Account) error
	UpdateEmail(accountID string, newEmail string) error
	UpdatePhoneNumber(accountID string, newPhone string) error
	LoadAssociations(account *models.Account) error
	FindReferralCode(code string) (*models.ReferralUser, error)
}

type authRepository struct {
	db *gorm.DB
}

func NewAuthRepository(db *gorm.DB) AuthRepository {
	return &authRepository{db}
}

func (r *authRepository) CreateAccountWithProfile(account *models.Account, role string, ownerID ...string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Omit("Owner", "Customer", "BusinessAdmin").Create(account).Error; err != nil {
			return err
		}

		switch role {
		case "customer":
			customerRecord := models.Customer{AccountID: account.AccountID}
			if account.Customer != nil && account.Customer.ReferralCode != nil {
				customerRecord.ReferralCode = account.Customer.ReferralCode
			}
			if err := tx.Create(&customerRecord).Error; err != nil {
				return err
			}

		case "owner":
			ownerRecord := models.Owner{AccountID: account.AccountID}
			if account.Owner != nil {
				if account.Owner.ReferralCode != nil {
					ownerRecord.ReferralCode = account.Owner.ReferralCode
				}
				if account.Owner.KycStatus != "" {
					ownerRecord.KycStatus = account.Owner.KycStatus
				}
				if account.Owner.KycVerifiedAt != nil {
					ownerRecord.KycVerifiedAt = account.Owner.KycVerifiedAt
				}
				if account.Owner.KtpName != nil {
					ownerRecord.KtpName = account.Owner.KtpName
				}
			}
			// Inherit verified KYC if user already holds a verified admin account.
			kychelper.InheritVerifiedKYCOnCreate(tx, account, "owner", &ownerRecord, nil)
			if err := tx.Create(&ownerRecord).Error; err != nil {
				return err
			}

		case "business_admin":
			inviteCode := "ADM-" + utils.GenerateRandomString(6)
			adminRecord := models.BusinessAdmin{
				AccountID:      account.AccountID,
				InvitationCode: &inviteCode,
			}
			if account.BusinessAdmin != nil {
				if account.BusinessAdmin.KycStatus != "" {
					adminRecord.KycStatus = account.BusinessAdmin.KycStatus
				}
				if account.BusinessAdmin.KycVerifiedAt != nil {
					adminRecord.KycVerifiedAt = account.BusinessAdmin.KycVerifiedAt
				}
				if account.BusinessAdmin.KtpName != nil {
					adminRecord.KtpName = account.BusinessAdmin.KtpName
				}
			}
			// Inherit verified KYC if user already holds a verified owner account.
			kychelper.InheritVerifiedKYCOnCreate(tx, account, "business_admin", nil, &adminRecord)
			if err := tx.Create(&adminRecord).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *authRepository) UpdateAccountStatus(accountID string, status string) error {
	return r.db.Model(&models.Account{}).
		Where("account_id = ?", accountID).
		Update("account_status", status).Error
}

func (r *authRepository) UpdateEmailVerified(accountID string, verifiedAt time.Time, newStatus string) error {
	updates := map[string]interface{}{
		"email_verified_at": verifiedAt,
	}
	if newStatus != "" {
		updates["account_status"] = newStatus
	}
	return r.db.Model(&models.Account{}).
		Where("account_id = ?", accountID).
		Updates(updates).Error
}

func (r *authRepository) UpdatePhoneVerified(accountID string, verifiedAt time.Time, newStatus string) error {
	updates := map[string]interface{}{
		"phone_verified_at": verifiedAt,
	}
	if newStatus != "" {
		updates["account_status"] = newStatus
	}
	return r.db.Model(&models.Account{}).
		Where("account_id = ?", accountID).
		Updates(updates).Error
}

// PhoneVariants generates common phone formatting variants (08xxx, 628xxx, +628xxx).
func PhoneVariants(identifier string) []string {
	clean := strings.TrimPrefix(identifier, "+")
	if strings.HasPrefix(clean, "08") {
		return []string{clean, "62" + clean[1:], "+62" + clean[1:]}
	} else if strings.HasPrefix(clean, "628") {
		return []string{clean, "0" + clean[2:], "+" + clean}
	}
	return []string{identifier, "+" + identifier, clean}
}

func (r *authRepository) FindByIdentifier(identifier string, roleGroup string) (*models.Account, error) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return nil, gorm.ErrRecordNotFound
	}

	query := r.db.Model(&models.Account{})
	if strings.Contains(identifier, "@") {
		query = query.Where("LOWER(email) = LOWER(?)", identifier)
	} else {
		query = query.Where("(phone_number IN ? OR LOWER(username) = LOWER(?))", PhoneVariants(identifier), identifier)
	}

	if roles := models.RolesInGroup(roleGroup); len(roles) > 0 {
		query = query.Where("role IN ?", roles)
	}

	var accounts []models.Account
	if err := query.Order("created_at ASC").Limit(2).Find(&accounts).Error; err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	if len(accounts) > 1 {
		return nil, ErrAmbiguousAccount
	}
	return &accounts[0], nil
}

func (r *authRepository) FindAllByIdentifier(identifier string, roleGroup ...string) ([]*models.Account, error) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return nil, nil
	}

	query := r.db.Model(&models.Account{})
	if strings.Contains(identifier, "@") {
		query = query.Where("LOWER(email) = LOWER(?)", identifier)
	} else {
		query = query.Where("(phone_number IN ? OR LOWER(username) = LOWER(?))", PhoneVariants(identifier), identifier)
	}

	if len(roleGroup) > 0 && roleGroup[0] != "" {
		if roles := models.RolesInGroup(roleGroup[0]); len(roles) > 0 {
			query = query.Where("role IN ?", roles)
		}
	}

	var accounts []*models.Account
	if err := query.Order("created_at ASC").Find(&accounts).Error; err != nil {
		return nil, err
	}
	return accounts, nil
}

func (r *authRepository) FindByID(id string) (*models.Account, error) {
	var account models.Account
	err := r.db.Where("account_id = ?", id).First(&account).Error
	if err != nil {
		return nil, err
	}
	return &account, nil
}

func (r *authRepository) Update(account *models.Account) error {
	return r.db.Save(account).Error
}

func (r *authRepository) UpdateEmail(accountID string, newEmail string) error {
	now := time.Now()
	return r.db.Model(&models.Account{}).
		Where("account_id = ?", accountID).
		Updates(map[string]interface{}{
			"email":             newEmail,
			"email_verified_at": &now,
			"account_status":    "active",
		}).Error
}

func (r *authRepository) UpdatePhoneNumber(accountID string, newPhone string) error {
	return r.db.Model(&models.Account{}).
		Where("account_id = ?", accountID).
		Update("phone_number", newPhone).Error
}

func (r *authRepository) LoadAssociations(account *models.Account) error {
	switch account.Role {
	case "customer":
		r.db.Model(account).Association("Customer").Find(&account.Customer)
	case "owner":
		r.db.Model(account).Association("Owner").Find(&account.Owner)
	case "business_admin":
		r.db.Model(account).Association("BusinessAdmin").Find(&account.BusinessAdmin)
	}
	return nil
}

func (r *authRepository) FindReferralCode(code string) (*models.ReferralUser, error) {
	var user models.ReferralUser
	cleanCode := strings.TrimSpace(code)
	if cleanCode == "" {
		return nil, gorm.ErrRecordNotFound
	}
	err := r.db.Table("operations.users").
		Where("LOWER(referral_code) = LOWER(?) AND is_active = true", cleanCode).
		First(&user).Error
	if err == nil {
		return &user, nil
	}

	var pubCode struct {
		Code     string `gorm:"column:code"`
		IsActive bool   `gorm:"column:is_active"`
	}
	if err2 := r.db.Table("public.referral_codes").
		Select("code, is_active").
		Where("LOWER(code) = LOWER(?) AND is_active = true", cleanCode).
		First(&pubCode).Error; err2 == nil {
		return &models.ReferralUser{
			ReferralCode: &pubCode.Code,
			IsActive:     pubCode.IsActive,
		}, nil
	}

	return nil, err
}