// Dormant legacy Experiment source retained for reference. It is not compiled
// into the application or dispatched by the active run service.
#include "simulation.hpp"

#include <algorithm>
#include <cmath>
#include <stdexcept>
#include <vector>

namespace crimson {

json experiment(const json& params) {
    const double low = params.at("speed_min").get<double>();
    const double high = params.at("speed_max").get<double>();
    const double angle = params.value("angle", 45.0);
    const double target = params.value("minimum_apogee", 10.0);
    const json sample_value = params.value("samples", json(8));
    if (!std::isfinite(low) || !std::isfinite(high) || low <= 0 || high <= 0)
        throw std::invalid_argument("speed bounds must be positive finite values");
    if (high <= low)
        throw std::invalid_argument("maximum speed must be greater than minimum speed");
    if (!std::isfinite(angle) || angle < 0 || angle > 90)
        throw std::invalid_argument("launch angle must be finite and between 0 and 90 degrees");
    if (!std::isfinite(target) || target < 0)
        throw std::invalid_argument("minimum apogee must be a non-negative finite value");
    if ((!sample_value.is_number_integer() && !sample_value.is_number_unsigned()) ||
        !std::isfinite(sample_value.get<double>()) ||
        sample_value.get<double>() < 2 || sample_value.get<double>() > 100)
        throw std::invalid_argument("sample count must be an integer from 2 to 100");
    const int count = sample_value.get<int>();
    std::vector<double> speeds, apogees, thresholds;
    speeds.reserve(count);
    apogees.reserve(count);
    thresholds.reserve(count);
    for (int i = 0; i < count; ++i) {
        const double fraction = static_cast<double>(i) / (count - 1);
        const double speed = i == 0 ? low : (i == count - 1 ? high : low + (high - low) * fraction);
        const json run = projectile(speed, angle, 9.81, 30.0, 0.02);
        speeds.push_back(speed);
        apogees.push_back(run.at("metadata").at("apogee_m").get<double>());
        thresholds.push_back(target);
    }
    const int passed = static_cast<int>(std::count_if(apogees.begin(), apogees.end(),
        [target](double height) { return height >= target; }));
    return result("experiment-lab", "Launch-speed sweep",
        {{"samples", count}, {"minimum_apogee_m", target}, {"passed", passed}, {"failed", count - passed}},
        json::array({signal("apogee vs launch speed", "m", speeds, apogees),
                     signal("requirement threshold", "m", speeds, thresholds)}));
}

}  // namespace crimson
