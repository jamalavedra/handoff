import AVFoundation
import Speech
import SwiftUI

// Dictation writes what's said after what was typed. It stays on the phone where iOS can do that.
@MainActor
final class Dictation: ObservableObject {
    @Published private(set) var listening = false
    @Published private(set) var problem: String?
    private let engine = AVAudioEngine()
    private var request: SFSpeechAudioBufferRecognitionRequest?
    private var recognition: SFSpeechRecognitionTask?

    func toggle(_ typed: String, _ write: @escaping (String) -> Void) {
        if listening { stop(); return }
        problem = nil
        Job {
            guard await Self.allowed() else { problem = "Allow the microphone and speech recognition for Handoff in Settings to dictate."; return }
            do { try start(typed, write) } catch { stop(); problem = "Couldn't start listening. Try again." }
        }
    }

    func stop() {
        guard listening else { return }
        listening = false
        engine.stop()
        engine.inputNode.removeTap(onBus: 0)
        request?.endAudio()
        recognition = nil
        request = nil
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
    }

    private nonisolated static func allowed() async -> Bool {
        let speech = await withCheckedContinuation { c in SFSpeechRecognizer.requestAuthorization { c.resume(returning: $0 == .authorized) } }
        guard speech else { return false }
        return await AVAudioApplication.requestRecordPermission()
    }

    private func start(_ typed: String, _ write: @escaping (String) -> Void) throws {
        guard let recognizer = SFSpeechRecognizer(), recognizer.isAvailable else { problem = "Dictation isn't available in this language right now."; return }
        try AVAudioSession.sharedInstance().setCategory(.record, mode: .measurement, options: .duckOthers)
        try AVAudioSession.sharedInstance().setActive(true)
        guard engine.inputNode.outputFormat(forBus: 0).sampleRate > 0 else { problem = "There's no microphone to listen with."; return }
        let r = SFSpeechAudioBufferRecognitionRequest()
        r.shouldReportPartialResults = true
        r.requiresOnDeviceRecognition = recognizer.supportsOnDeviceRecognition
        request = r
        listening = true
        Self.tap(engine.inputNode, into: r)
        engine.prepare()
        try engine.start()
        let start = typed.isEmpty || typed.last?.isWhitespace == true ? typed : typed + " "
        recognition = recognizer.recognitionTask(with: r) { [weak self] result, error in
            let said = result?.bestTranscription.formattedString, over = error != nil || result?.isFinal == true
            Job { @MainActor in
                guard let self, self.request === r else { return } // stopped, or listening anew
                if let said { write(start + said) }
                if over { self.stop() }
            }
        }
    }

    // Off the main actor: the audio thread calls the tap.
    private nonisolated static func tap(_ node: AVAudioInputNode, into r: SFSpeechAudioBufferRecognitionRequest) {
        node.installTap(onBus: 0, bufferSize: 1024, format: node.outputFormat(forBus: 0)) { buffer, _ in r.append(buffer) }
    }
}
