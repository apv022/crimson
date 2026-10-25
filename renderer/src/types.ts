export type RunHandler = (request: CrimsonRequest) => Promise<void>;
export type RegisterRunHandler = (tool: string, handler: () => void) => void;
