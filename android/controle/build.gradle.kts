plugins {
    alias(libs.plugins.android.application)
}

android {
    namespace = "com.paulofsantos.idpb.controle"

    defaultConfig {
        applicationId = "com.paulofsantos.idpb.controle"
    }
}

dependencies {
    implementation(project(":core"))
    testImplementation(libs.junit)
    testImplementation(libs.json)
}
