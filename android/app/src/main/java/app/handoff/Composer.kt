package app.handoff

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Bundle
import android.speech.RecognitionListener
import android.speech.RecognizerIntent
import android.speech.SpeechRecognizer
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.input.InputTransformation
import androidx.compose.foundation.text.input.TextFieldLineLimits
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.foundation.text.input.setTextAndPlaceCursorAtEnd
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilledIconButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.LocalTextStyle
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.content.ContextCompat

/** Speech to text into a draft. toggle takes what's typed so far; the words go after it. */
class Dictation(val available: Boolean, val listening: Boolean, val toggle: (String) -> Unit, val stop: () -> Unit)

@Composable
fun rememberDictation(onText: (String) -> Unit): Dictation {
    val ctx = LocalContext.current
    val store = LocalStore.current
    val available = remember { SpeechRecognizer.isRecognitionAvailable(ctx) }
    var listening by remember { mutableStateOf(false) }
    var base by remember { mutableStateOf("") }
    var recognizer by remember { mutableStateOf<SpeechRecognizer?>(null) }
    val write by rememberUpdatedState(onText)

    fun stop() {
        listening = false
        recognizer?.destroy()
        recognizer = null
    }

    fun start() {
        val r = SpeechRecognizer.createSpeechRecognizer(ctx)
        recognizer = r
        listening = true
        r.setRecognitionListener(object : RecognitionListener {
            private fun hear(b: Bundle?) {
                b?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)?.firstOrNull()?.let { write(appendSpoken(base, it)) }
            }
            override fun onPartialResults(b: Bundle?) = hear(b)
            override fun onResults(b: Bundle?) { hear(b); stop() }
            override fun onError(error: Int) {
                stop()
                when (error) {
                    SpeechRecognizer.ERROR_NO_MATCH, SpeechRecognizer.ERROR_SPEECH_TIMEOUT -> store.say("Didn't catch anything. Try again a little closer to the mic.")
                    SpeechRecognizer.ERROR_NETWORK, SpeechRecognizer.ERROR_NETWORK_TIMEOUT -> store.say("Dictation needs a connection. Check your network and try again.")
                    SpeechRecognizer.ERROR_CLIENT -> Unit // stopped by us
                    else -> store.say("Dictation stopped unexpectedly. Try again.")
                }
            }
            override fun onReadyForSpeech(b: Bundle?) = Unit
            override fun onBeginningOfSpeech() = Unit
            override fun onRmsChanged(v: Float) = Unit
            override fun onBufferReceived(b: ByteArray?) = Unit
            override fun onEndOfSpeech() = Unit
            override fun onEvent(type: Int, b: Bundle?) = Unit
        })
        r.startListening(Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH)
            .putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
            .putExtra(RecognizerIntent.EXTRA_PARTIAL_RESULTS, true))
    }
    val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { ok ->
        if (ok) start() else store.say("Microphone access is off. Allow it in this app's settings to dictate.")
    }
    DisposableEffect(Unit) { onDispose { recognizer?.destroy() } }
    return Dictation(available, listening, { typed ->
        base = typed
        when {
            listening -> stop()
            ContextCompat.checkSelfPermission(ctx, Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED -> start()
            else -> ask.launch(Manifest.permission.RECORD_AUDIO)
        }
    }, ::stop)
}

/** Where a message is written: extras above the text, buttons beside it, Send at the end. */
@Composable
fun Composer(
    draft: TextFieldState,
    placeholder: String,
    canSend: Boolean,
    sending: Boolean,
    onSend: () -> Unit,
    above: @Composable ColumnScope.() -> Unit = {},
    buttons: @Composable RowScope.() -> Unit = {},
) {
    val dictation = rememberDictation(draft::setTextAndPlaceCursorAtEnd)
    Surface(Modifier.padding(horizontal = 12.dp, vertical = 8.dp).fillMaxWidth(), shape = RoundedCornerShape(20.dp), color = hc.card, border = BorderStroke(1.dp, hc.border), shadowElevation = 2.dp) {
        Column(Modifier.padding(4.dp)) {
            above()
            BasicTextField(
                draft,
                Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 10.dp).semantics { contentDescription = placeholder },
                textStyle = LocalTextStyle.current.copy(color = hc.fg, fontSize = 16.sp, lineHeight = 22.sp), lineLimits = TextFieldLineLimits.MultiLine(maxHeightInLines = 6), cursorBrush = SolidColor(hc.fg),
                keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences),
                // Typing takes over from the voice.
                inputTransformation = InputTransformation { if (dictation.listening) dictation.stop() },
                decorator = { field -> Box { if (draft.text.isEmpty()) Text(placeholder, color = hc.mutedFg, fontSize = 16.sp, maxLines = 1); field() } },
            )
            Row(verticalAlignment = Alignment.CenterVertically) {
                buttons()
                if (dictation.available) IconBtn(
                    if (dictation.listening) Icons.Outlined.GraphicEq else Icons.Outlined.Mic, if (dictation.listening) "Stop dictating" else "Dictate",
                    { dictation.toggle(draft.text.toString()) }, tint = if (dictation.listening) hc.destructive else hc.mutedFg,
                )
                Spacer(Modifier.weight(1f))
                FilledIconButton(
                    { dictation.stop(); onSend() }, enabled = canSend && !sending, shape = CircleShape,
                    colors = IconButtonDefaults.filledIconButtonColors(containerColor = hc.primary, contentColor = hc.primaryFg, disabledContainerColor = hc.accent, disabledContentColor = hc.mutedFg),
                ) {
                    if (sending) CircularProgressIndicator(Modifier.size(18.dp), color = hc.mutedFg, strokeWidth = 2.dp)
                    else Icon(Icons.Outlined.ArrowUpward, "Send", Modifier.size(20.dp))
                }
            }
        }
    }
}
