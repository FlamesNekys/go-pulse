package postgres

// AtlasModels возвращает GORM-модели для генерации схемы Atlas.
// Держим здесь, потому что сами модели (habitModel/completionModel) приватные.
func AtlasModels() []any {
	return []any{&habitModel{}, &completionModel{}}
}
