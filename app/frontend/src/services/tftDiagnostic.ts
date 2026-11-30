import * as TFTDiagnosticService from '../../bindings/github.com/dongguo4812/My-LiveHub/app/internal/games/tft/tftdiagnosticservice.js'

export type TFTDiagnosticReport = Awaited<ReturnType<typeof TFTDiagnosticService.RunTFTDiagnostic>>

export const runTFTDiagnostic = () => TFTDiagnosticService.RunTFTDiagnostic() as Promise<TFTDiagnosticReport>
