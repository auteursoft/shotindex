#!/usr/bin/env python3
"""Synthesise test audio for shotindex: music with and without drums,
applause, room tone. Speech comes from ffmpeg's flite voice (see
make-test-media.sh). Needs numpy. Usage: synth_audio.py OUTDIR"""
import sys, wave, os
import numpy as np

SR = 48000
rng = np.random.default_rng(7)


def save(path, x, peak=0.5):
    x = x / (np.max(np.abs(x)) + 1e-9) * peak
    with wave.open(path, "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(SR)
        w.writeframes((x * 32767).astype("<i2").tobytes())


def tone(freq, dur, harmonics=(1, 0.5, 0.33, 0.2, 0.1), decay=3.0):
    t = np.arange(int(dur * SR)) / SR
    x = sum(a * np.sin(2 * np.pi * freq * (i + 1) * t) for i, a in enumerate(harmonics))
    return x * np.exp(-decay * t)


def place(buf, x, at):
    i = int(at * SR)
    n = min(len(x), len(buf) - i)
    if n > 0:
        buf[i:i + n] += x[:n]


def dance(dur=40, bpm=122):
    """Four-on-the-floor with bass, chords and a lead line."""
    buf = np.zeros(int(dur * SR))
    beat = 60 / bpm
    t = np.arange(int(0.25 * SR)) / SR
    kick = np.sin(2 * np.pi * (45 + 110 * np.exp(-28 * t)) * t) * np.exp(-9 * t)
    hat = rng.standard_normal(int(0.05 * SR)) * np.exp(-90 * np.arange(int(0.05 * SR)) / SR)
    snare = rng.standard_normal(int(0.15 * SR)) * np.exp(-25 * np.arange(int(0.15 * SR)) / SR)
    chords = [(110.0, 130.81, 164.81), (87.31, 130.81, 174.61), (98.0, 123.47, 146.83), (82.41, 123.47, 164.81)]
    lead = [440, 523.25, 587.33, 659.25, 587.33, 523.25, 493.88, 440]
    n = int(dur / beat)
    for b in range(n):
        at = b * beat
        place(buf, kick * 1.0, at)
        place(buf, hat * 0.25, at + beat / 2)
        if b % 2 == 1:
            place(buf, snare * 0.4, at)
        ch = chords[(b // 4) % 4]
        place(buf, tone(ch[0] / 2, beat * 0.9, (1, 0.6, 0.3), 2.0) * 0.6, at)
        if b % 4 == 0:
            for f in ch:
                place(buf, tone(f * 2, beat * 4, (1, 0.4, 0.2), 0.4) * 0.18, at)
        place(buf, tone(lead[b % 8], beat * 0.5, (1, 0.3, 0.1), 5.0) * 0.25, at)
        place(buf, tone(lead[(b + 3) % 8], beat * 0.5, (1, 0.3, 0.1), 5.0) * 0.2, at + beat / 2)
    return buf


def ballad(dur=40, bpm=66):
    """Piano-like arpeggios and sustained strings, no drums."""
    buf = np.zeros(int(dur * SR))
    beat = 60 / bpm
    prog = [(146.83, 185.0, 220.0), (110.0, 138.59, 164.81), (123.47, 146.83, 185.0), (92.5, 116.54, 138.59),
            (98.0, 123.47, 146.83), (73.42, 92.5, 110.0), (98.0, 123.47, 146.83), (110.0, 138.59, 164.81)]
    n = int(dur / beat)
    t = np.arange(int(beat * 2 * SR)) / SR
    for b in range(n):
        ch = prog[(b // 2) % 8]
        at = b * beat
        for k, f in enumerate((ch[0], ch[1], ch[2], ch[1] * 2)):
            place(buf, tone(f * 2, beat * 1.5, (1, 0.5, 0.25, 0.12), 2.2) * 0.5, at + k * beat / 4)
        if b % 2 == 0:
            env = np.minimum(1, t * 3) * np.minimum(1, (t[-1] - t) * 3)
            for f in ch:
                vib = 1 + 0.004 * np.sin(2 * np.pi * 5.5 * t)
                place(buf, np.sin(2 * np.pi * f * vib * t) * env * 0.12, at)
            place(buf, tone(ch[0] / 2, beat * 2, (1, 0.5, 0.2), 0.8) * 0.4, at)
    return buf


def applause(dur=20, people=60):
    buf = np.zeros(int(dur * SR))
    clap_len = int(0.02 * SR)
    for _ in range(people):
        rate = rng.uniform(3.0, 5.5)
        t0 = rng.uniform(0, 0.4)
        colour = rng.uniform(0.3, 0.9)
        gain = rng.uniform(0.3, 1.0)
        while t0 < dur:
            c = rng.standard_normal(clap_len) * np.exp(-np.arange(clap_len) / (0.004 * SR))
            c = np.diff(np.concatenate([[0], c])) * colour + c * (1 - colour)
            place(buf, c * gain, t0)
            t0 += 1 / rate + rng.normal(0, 0.02)
    cheer = rng.standard_normal(len(buf)) * 0.05
    return buf + cheer


def roomtone(dur=30):
    white = rng.standard_normal(int(dur * SR))
    spec = np.fft.rfft(white)
    f = np.fft.rfftfreq(len(white), 1 / SR)
    spec /= np.sqrt(np.maximum(f, 20))
    return np.fft.irfft(spec, len(white))


if __name__ == "__main__":
    out = sys.argv[1]
    os.makedirs(out, exist_ok=True)
    save(os.path.join(out, "dance.wav"), dance(), 0.6)
    save(os.path.join(out, "ballad.wav"), ballad(), 0.4)
    save(os.path.join(out, "applause.wav"), applause(), 0.5)
    save(os.path.join(out, "roomtone.wav"), roomtone(), 0.004)
    hum = np.sin(2 * np.pi * 60 * np.arange(20 * SR) / SR) + 0.5 * np.sin(2 * np.pi * 120 * np.arange(20 * SR) / SR)
    save(os.path.join(out, "hum.wav"), hum * 0.02 + roomtone(20) / np.max(np.abs(roomtone(20))) * 0.004, 0.03)
