model Motor "Brushed DC motor; the winding temperature is an input"
  parameter Real V(unit="V") = 12 "supply";
  parameter Real R0(unit="Ohm") = 0.5 "winding resistance at 20 degC";
  parameter Real alpha(unit="1/K") = 0.00393 "copper";
  parameter Real K(unit="N.m/A") = 0.05 "torque and back-EMF constant";
  parameter Real J(unit="kg.m2") = 1e-3;
  parameter Real b(unit="N.m.s/rad") = 1e-3 "viscous friction";
  input Real temperature(unit="degC", start=20);
  output Real speed(unit="rad/s", start=0, fixed=true);
  output Real loss(unit="W") "copper loss";
  output Real current(unit="A");
protected
  Real R(unit="Ohm");
equation
  R = R0*(1 + alpha*(temperature - 20));
  V = R*current + K*speed;
  J*der(speed) = K*current - b*speed;
  loss = R*current^2;
end Motor;
