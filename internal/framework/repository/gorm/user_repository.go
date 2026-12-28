package gormrepo

import (
	"context"
	"slices"
	"time"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type userRepo struct {
	db *gorm.DB
}

func NewUserRepository(db *gorm.DB) domain.UserRepository {
	return &userRepo{db: db}
}

func (r *userRepo) Create(ctx context.Context, user *domain.User) (uint, error) {
	record := models.UserModelFromDomain(user)

	if err := conn(ctx, r.db).Create(record).Error; err != nil {
		return 0, err
	}

	record.UserModelUpdateDomain(user)

	return record.ID, nil
}

func (r *userRepo) FindAll(ctx context.Context, params domain.PaginationParams) (*domain.PaginatedResult[domain.User], error) {
	var records []models.UserModel
	var total int64

	query := conn(ctx, r.db).Model(&models.UserModel{})

	if err := query.Count(&total).Error; err != nil {
		return nil, err
	}

	offset := (params.Page - 1) * params.PageSize
	if err := query.Limit(params.PageSize).Offset(offset).Order("id ASC").Find(&records).Error; err != nil {
		return nil, err
	}

	totalPages := int((total + int64(params.PageSize) - 1) / int64(params.PageSize))

	var users []domain.User
	for _, r := range records {
		user := r.UserModelToDomain()
		users = append(users, *user)
	}
	page := make([]*domain.User, len(users))
	for i := range users {
		page[i] = &users[i]
	}
	if err := r.loadRoles(ctx, page...); err != nil {
		return nil, err
	}

	return &domain.PaginatedResult[domain.User]{
		Items:      users,
		TotalItems: total,
		Page:       params.Page,
		PageSize:   params.PageSize,
		TotalPages: totalPages,
	}, nil
}

func (r *userRepo) FindById(ctx context.Context, id uint) (*domain.User, error) {
	var record models.UserModel
	if err := conn(ctx, r.db).Find(&record, id).Error; err != nil {
		return nil, err
	}

	if record.ID == 0 {
		return nil, domain.ErrUserNotFound
	}

	user := record.UserModelToDomain()
	if err := r.loadRoles(ctx, user); err != nil {
		return nil, err
	}

	return user, nil
}

func (r *userRepo) FindByEmail(ctx context.Context, email string) (*domain.User, error) {
	var record models.UserModel
	result := conn(ctx, r.db).Where("email = ?", email).Limit(1).Find(&record)
	if result.Error != nil {
		return nil, result.Error
	}

	if result.RowsAffected == 0 {
		return nil, domain.ErrUserNotFound
	}

	user := record.UserModelToDomain()
	if err := r.loadRoles(ctx, user); err != nil {
		return nil, err
	}

	return user, nil
}

func (r *userRepo) Update(ctx context.Context, user *domain.User) error {
	record := models.UserModelFromDomain(user)
	if err := conn(ctx, r.db).
		Model(&models.UserModel{}).
		Where("id = ?", record.ID).
		// every column, so a zero value, such as false or "", is stored too;
		// the id and the creation time do not change
		Select("*").
		Omit("id", "created_at").
		UpdateColumns(record).
		Error; err != nil {
		return err
	}

	record.UserModelUpdateDomain(user)

	return nil
}

func (r *userRepo) Delete(ctx context.Context, id uint) error {
	result := conn(ctx, r.db).Delete(&models.UserModel{}, id)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

func (r *userRepo) GrantRole(ctx context.Context, userID uint, role domain.Role) error {
	var users int64
	if err := conn(ctx, r.db).Model(&models.UserModel{}).Where("id = ?", userID).Count(&users).Error; err != nil {
		return err
	}
	if users == 0 {
		return domain.ErrUserNotFound
	}

	record := models.UserRoleModel{UserID: userID, Role: role, CreatedAt: time.Now()}
	// a role the user has already is left as it is
	return conn(ctx, r.db).Clauses(clause.OnConflict{DoNothing: true}).Create(&record).Error
}

func (r *userRepo) RevokeRole(ctx context.Context, userID uint, role domain.Role) error {
	return conn(ctx, r.db).
		Where("user_id = ? AND role = ?", userID, role).
		Delete(&models.UserRoleModel{}).
		Error
}

func (r *userRepo) LockUsers(ctx context.Context, ids ...uint) error {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)

	// one SELECT ... FOR UPDATE, which locks the rows in the order of the ids
	var locked []uint
	return conn(ctx, r.db).
		Model(&models.UserModel{}).
		Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate}).
		Where("id IN ?", ids).
		Order("id").
		Pluck("id", &locked).
		Error
}

// loadRoles reads the roles of users, just read from the database, in one
// query for all of them, in the order of their names. A user without roles
// keeps none (nil).
func (r *userRepo) loadRoles(ctx context.Context, users ...*domain.User) error {
	if len(users) == 0 {
		return nil
	}

	ids := make([]uint, len(users))
	byID := make(map[uint]*domain.User, len(users))
	for i, user := range users {
		ids[i] = user.ID
		byID[user.ID] = user
	}

	var records []models.UserRoleModel
	if err := conn(ctx, r.db).Where("user_id IN ?", ids).Order("user_id, role").Find(&records).Error; err != nil {
		return err
	}
	for _, record := range records {
		user := byID[record.UserID]
		user.Roles = append(user.Roles, record.Role)
	}

	return nil
}
