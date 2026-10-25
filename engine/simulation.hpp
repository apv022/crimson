#pragma once

// Legacy C++ Experiment contract only. Active physics and Experiment requests
// use kernels/mechanics_solver.py and this header is intentionally not built.

#include <string>
#include <vector>

#include <nlohmann/json.hpp>

namespace crimson {

using json = nlohmann::json;

json signal(const std::string& label, const std::string& unit,
            const std::vector<double>& time, const std::vector<double>& values);
json result(const std::string& tool, const std::string& title,
            const json& metadata, const json& signals);
json projectile(double speed, double angle_deg, double gravity,
                double duration, double dt);
json experiment(const json& params);

}  // namespace crimson
