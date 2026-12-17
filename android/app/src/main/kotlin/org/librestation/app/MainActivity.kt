package org.librestation.app

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.viewModels
import org.librestation.app.ui.StationApp
import org.librestation.app.ui.theme.StationTheme

class MainActivity : ComponentActivity() {
    private val vm: StationViewModel by viewModels()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setContent {
            StationTheme {
                StationApp(vm)
            }
        }
    }
}
