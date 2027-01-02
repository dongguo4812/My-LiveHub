class LiveHubMicAnalyser extends AudioWorkletProcessor {
  constructor() {
    super();
    this.sampleCount = 0;
    this.sumSquares = 0;
    this.samplesPerUpdate = Math.max(1, Math.round(sampleRate / 30));
  }

  process(inputs) {
    const channel = inputs[0]?.[0];
    if (!channel || channel.length === 0) return true;

    // Accumulate exact sample windows so the average update rate is 30 Hz.
    for (let i = 0; i < channel.length; i++) {
      this.sumSquares += channel[i] * channel[i];
      this.sampleCount++;
      if (this.sampleCount >= this.samplesPerUpdate) {
        this.port.postMessage({ rms: Math.sqrt(this.sumSquares / this.sampleCount) });
        this.sampleCount = 0;
        this.sumSquares = 0;
      }
    }
    return true;
  }
}

registerProcessor('livehub-mic-analyser', LiveHubMicAnalyser);
