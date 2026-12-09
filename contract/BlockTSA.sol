// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

contract BlockTSA {
    event Timestamp(bytes32 indexed digestHigh, bytes32 indexed digestLow);

    function stamp(bytes32 digestHigh, bytes32 digestLow) external {
        emit Timestamp(digestHigh, digestLow);
    }
}
