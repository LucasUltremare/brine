import React from "react";
import { Composition } from "remotion";
import "./theme.css";
import { BrinePromo, PROMO_DURATION_FRAMES } from "./BrinePromo";
import { LogoScene } from "./scenes/LogoScene";

export const RemotionRoot: React.FC = () => {
  return (
    <>
      <Composition
        id="BrinePromo"
        component={BrinePromo}
        durationInFrames={PROMO_DURATION_FRAMES}
        fps={30}
        width={1920}
        height={1080}
      />
      <Composition id="LogoIntro" component={LogoScene} durationInFrames={150} fps={30} width={1920} height={1080} />
    </>
  );
};
