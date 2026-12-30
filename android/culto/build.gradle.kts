plugins {
    alias(libs.plugins.android.application)
}

// Release signing comes from Gradle properties or the environment. The keystore
// lives outside the repository.
val signing = listOf("IDPB_KEYSTORE", "IDPB_KEYSTORE_PASSWORD", "IDPB_KEY_ALIAS", "IDPB_KEY_PASSWORD")
    .map { providers.gradleProperty(it).orElse(providers.environmentVariable(it)).orNull }
    .takeIf { values -> values.none { it.isNullOrEmpty() } }
    ?.filterNotNull()

android {
    namespace = "com.paulofsantos.idpb.culto"
    compileSdk = 36

    defaultConfig {
        applicationId = "com.paulofsantos.idpb.culto"
        minSdk = 26
        targetSdk = 36
        versionCode = providers.gradleProperty("app.versionCode").get().toInt()
        versionName = providers.gradleProperty("app.versionName").get()
    }

    signingConfigs {
        if (signing != null) {
            create("release") {
                val (store, storePass, alias, keyPass) = signing
                storeFile = file(store)
                storePassword = storePass
                keyAlias = alias
                keyPassword = keyPass
            }
        }
    }

    buildTypes {
        debug {
            applicationIdSuffix = ".debug"
            buildConfigField("String", "SERVER_URL", "\"http://127.0.0.1:8086\"")
        }
        release {
            buildConfigField("String", "SERVER_URL", "\"https://idpbpp-culto.paulofsantos.com\"")
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"))
            signingConfig = signingConfigs.findByName("release")
        }
    }

    buildFeatures {
        buildConfig = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

dependencies {
    implementation(project(":core"))
}
