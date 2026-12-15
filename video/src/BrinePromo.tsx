import React from "react";
import { TransitionSeries, linearTiming } from "@remotion/transitions";
import { fade } from "@remotion/transitions/fade";
import { LogoScene } from "./scenes/LogoScene";
import { WhatIsBrineScene } from "./scenes/WhatIsBrineScene";
import { CreateSessionScene } from "./scenes/CreateSessionScene";
import { AskBrineScene } from "./scenes/AskBrineScene";
import { ParallelAgentsScene } from "./scenes/ParallelAgentsScene";
import { ReviewPublishScene } from "./scenes/ReviewPublishScene";
import { OutroScene } from "./scenes/OutroScene";

const TRANSITION_FRAMES = 15;

export const PROMO_DURATION_FRAMES = 140 + 240 + 210 + 255 + 270 + 270 + 185 - 6 * TRANSITION_FRAMES; // 1480 frames (~49.3s @ 30fps)

export const BrinePromo: React.FC = () => {
  const transition = (
    <TransitionSeries.Transition presentation={fade()} timing={linearTiming({ durationInFrames: TRANSITION_FRAMES })} />
  );

  return (
    <TransitionSeries>
      <TransitionSeries.Sequence durationInFrames={140}>
        <LogoScene subtitle="Isolated AI coding sessions" />
      </TransitionSeries.Sequence>
      {transition}
      <TransitionSeries.Sequence durationInFrames={240}>
        <WhatIsBrineScene />
      </TransitionSeries.Sequence>
      {transition}
      <TransitionSeries.Sequence durationInFrames={210}>
        <CreateSessionScene />
      </TransitionSeries.Sequence>
      {transition}
      <TransitionSeries.Sequence durationInFrames={255}>
        <AskBrineScene />
      </TransitionSeries.Sequence>
      {transition}
      <TransitionSeries.Sequence durationInFrames={270}>
        <ParallelAgentsScene />
      </TransitionSeries.Sequence>
      {transition}
      <TransitionSeries.Sequence durationInFrames={270}>
        <ReviewPublishScene />
      </TransitionSeries.Sequence>
      {transition}
      <TransitionSeries.Sequence durationInFrames={185}>
        <OutroScene />
      </TransitionSeries.Sequence>
    </TransitionSeries>
  );
};
