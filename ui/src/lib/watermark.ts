// Flow control between xterm.js and the daemon (a watermark): when
// too much output is waiting to be rendered, ask the daemon to pause; resume
// once xterm.js catches up.

export const HIGH = 256 * 1024;
export const LOW = 64 * 1024;

export class Watermark {
  private pending = 0;
  private paused = false;

  constructor(
    private readonly onPause: () => void,
    private readonly onResume: () => void,
    private readonly high = HIGH,
    private readonly low = LOW,
  ) {}

  /** Call before term.write(data). */
  writing(n: number): void {
    this.pending += n;
    if (!this.paused && this.pending > this.high) {
      this.paused = true;
      this.onPause();
    }
  }

  /** Call from term.write's callback. */
  written(n: number): void {
    this.pending = Math.max(0, this.pending - n);
    if (this.paused && this.pending < this.low) {
      this.paused = false;
      this.onResume();
    }
  }

  reset(): void {
    this.pending = 0;
    this.paused = false;
  }
}
