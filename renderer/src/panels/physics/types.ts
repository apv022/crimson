export type ForceInput = { fx: number; fy: number; point_x: number; point_y: number };

export type RigidBody = {
  id: string;
  name: string;
  x: number;
  y: number;
  theta: number;
  vx: number;
  vy: number;
  omega: number;
  mass: number;
  inertia: number;
  gravity: number;
  torque: number;
  forces: ForceInput[];
};

const BODY_POSITIONS: Array<[number, number]> = [
  [0, 0], [2, 0], [-2, 0], [0, 2], [0, -2], [2, 2], [-2, 2], [2, -2], [-2, -2],
];
for (let row = -2; row <= 2; row += 1) {
  for (let column = -3; column <= 3; column += 1) {
    const position: [number, number] = [column * 2, row * 2];
    if (!BODY_POSITIONS.some(([x, y]) => x === position[0] && y === position[1])) BODY_POSITIONS.push(position);
  }
}

export function createBody(index: number): RigidBody {
  const [x, y] = BODY_POSITIONS[index - 1] ?? [0, 0];
  return {
    id: `body-${index}`,
    name: `Body ${index}`,
    x,
    y,
    theta: 0,
    vx: 0,
    vy: 0,
    omega: 0,
    mass: 1,
    inertia: 1,
    gravity: 9.81,
    torque: 0,
    forces: [{ fx: 0, fy: 0, point_x: 0, point_y: 0 }],
  };
}
