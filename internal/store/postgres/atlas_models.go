package postgres

// AtlasModels возвращает GORM-модели для генерации схемы Atlas.
func AtlasModels() []any {
	return []any{&habitModel{}, &completionModel{}, &userModel{}, &identityModel{},
		&refreshTokenModel{}, &categoryModel{}, &shareModel{}}
}
