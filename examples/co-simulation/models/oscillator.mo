model Oscillator "Mass on a spring with viscous damping"
  parameter Real m(unit="kg") = 1;
  parameter Real k(unit="N/m") = 40;
  parameter Real c(unit="N.s/m") = 2;
  output Real x(unit="m", start=0.1, fixed=true) "displacement";
  output Real v(unit="m/s", start=0, fixed=true) "velocity";
equation
  der(x) = v;
  m*der(v) = -k*x - c*v;
end Oscillator;
