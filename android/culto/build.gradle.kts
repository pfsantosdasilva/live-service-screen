plugins {
    alias(libs.plugins.android.application)
}

android {
    namespace = "com.paulofsantos.idpb.culto"

    defaultConfig {
        applicationId = "com.paulofsantos.idpb.culto"
    }
}

dependencies {
    implementation(project(":core"))
}
