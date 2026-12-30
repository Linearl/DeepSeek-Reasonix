package builtin

// Keep the production saver in an external-package test. Importing control
// here would create a control -> agent -> builtin test dependency cycle.
const ImageResponseCapForSaveTest = imageGenB64ResponseCap

var (
	GenerateImageConfigForSaveTest = generateImageTestConfig
	ImageOutputForSaveTest         = imageOutOverride
)
