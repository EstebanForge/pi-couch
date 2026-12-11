// AudioWorklet processor: forwards mono input as Float32 chunks the page
// accumulates. Kept dumb on purpose - no state, no gain, no resampling
// here; the page owns everything past capture.
class PcmTap extends AudioWorkletProcessor {
	process(inputs) {
		const ch = inputs[0]?.[0];
		if (ch && ch.length > 0) this.port.postMessage(ch.slice(0));
		return true;
	}
}
registerProcessor("pcm-tap", PcmTap);
