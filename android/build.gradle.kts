plugins {
    alias(libs.plugins.android.application) apply false
    // No kotlin.android: AGP 9 brings Kotlin support itself and refuses that plugin.
    alias(libs.plugins.kotlin.compose) apply false
    alias(libs.plugins.kotlin.serialization) apply false
}
