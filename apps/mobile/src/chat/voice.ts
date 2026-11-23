import { useCallback } from 'react';
import {
  AudioModule,
  RecordingPresets,
  setAudioModeAsync,
  useAudioRecorder,
  useAudioRecorderState,
} from 'expo-audio';
import { File } from 'expo-file-system';

import type { PickedFile } from './media';

export interface VoiceRecorder {
  recording: boolean;
  start(): Promise<void>;
  stop(): Promise<void>;
}

/** Records an encrypted-media-ready voice note using Expo's native audio APIs. */
export function useVoiceRecorder(onRecording: (file: PickedFile) => Promise<void>): VoiceRecorder {
  const recorder = useAudioRecorder(RecordingPresets.HIGH_QUALITY);
  const state = useAudioRecorderState(recorder);

  const start = useCallback(async () => {
    const permission = await AudioModule.requestRecordingPermissionsAsync();
    if (!permission.granted) {
      throw new Error('Microphone access is required to record voice notes.');
    }
    await setAudioModeAsync({ playsInSilentMode: true, allowsRecording: true });
    await recorder.prepareToRecordAsync();
    recorder.record();
  }, [recorder]);

  const stop = useCallback(async () => {
    await recorder.stop();
    const uri = recorder.uri;
    if (uri === null) {
      throw new Error('The voice note could not be saved.');
    }
    const file = new File(uri);
    const size = file.exists ? (file.info().size ?? 0) : 0;
    await onRecording({
      uri,
      name: `voice-note-${Date.now()}.m4a`,
      type: 'audio/m4a',
      size,
    });
  }, [onRecording, recorder]);

  return { recording: state.isRecording, start, stop };
}
